package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wsk0715/agent-board/internal/config"
	"github.com/wsk0715/agent-board/internal/model"
	"github.com/wsk0715/agent-board/internal/store"
)

const testToken = "test-token-0123456789abcdef0123456789" // dummy

func TestServerStartsServesAndStops(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Addr:    "127.0.0.1:0",
		DataDir: filepath.Join(dir, "data"),
		Token:   testToken,
		Actors:  []model.Actor{{ID: "owner", Kind: model.ActorUser}},
	}
	logs := &bytes.Buffer{}
	srv, err := New(cfg, Options{Version: "t", Logger: slog.New(slog.NewJSONHandler(logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	addr, err := srv.Start()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "agb.db")); err != nil {
		t.Errorf("database file not created in data dir: %v", err)
	}

	resp, err := http.Get("http://" + addr + "/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" {
		t.Errorf("health = %v", body)
	}

	req, _ := http.NewRequest("GET", "http://"+addr+"/v1/actors/me", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("X-Actor", "owner")
	req.Header.Set("X-Session-Id", "s1")
	req.Header.Set("X-Client-Host", "h1")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != 200 {
		t.Errorf("actors/me = %d", resp2.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if _, err := http.Get("http://" + addr + "/v1/health"); err == nil {
		t.Error("server still accepting connections after Shutdown")
	}
}

func TestStartFailureClosesStore(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	dataDir := filepath.Join(t.TempDir(), "data")
	cfg := &config.Config{
		Addr:    busy.Addr().String(),
		DataDir: dataDir,
		Token:   testToken,
		Actors:  []model.Actor{{ID: "owner", Kind: model.ActorUser}},
	}
	srv, err := New(cfg, Options{Version: "t", Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Start(); err == nil {
		t.Fatal("Start succeeded on an address already in use")
	}
	if _, _, err := srv.store.ListProjects(context.Background(), store.ProjectFilter{}); err == nil {
		t.Fatal("store is still open after a failed Start")
	}
	if err := os.Remove(filepath.Join(dataDir, "agb.db")); err != nil {
		t.Fatalf("database file is still held after a failed Start: %v", err)
	}
}

func TestShutdownClosesOpenEventStreams(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Addr:    "127.0.0.1:0",
		DataDir: filepath.Join(dir, "data"),
		Token:   testToken,
		Actors:  []model.Actor{{ID: "owner", Kind: model.ActorUser}},
	}
	srv, err := New(cfg, Options{Version: "t", Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	addr, err := srv.Start()
	if err != nil {
		t.Fatal(err)
	}

	req, _ := http.NewRequest("GET", "http://"+addr+"/v1/events/stream", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("X-Actor", "owner")
	req.Header.Set("X-Session-Id", "s-stream")
	req.Header.Set("X-Client-Host", "h1")
	resp, err := (&http.Client{Timeout: 0}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("stream status = %d, want 200", resp.StatusCode)
	}

	readDone := make(chan error, 1)
	go func() {
		_, err := io.ReadAll(resp.Body)
		readDone <- err
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown with open stream failed: %v", err)
	}
	select {
	case err := <-readDone:
		if err != nil {
			t.Errorf("stream body read after shutdown = %v, want clean EOF", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("open event stream did not close on Shutdown")
	}
}

func TestServerPersistsRegisteredActorAcrossRestart(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	newCfg := func() *config.Config {
		return &config.Config{
			Addr:    "127.0.0.1:0",
			DataDir: dataDir,
			Token:   testToken,
			Actors:  []model.Actor{{ID: "owner", Kind: model.ActorUser}},
		}
	}

	srv1, err := New(newCfg(), Options{Version: "t", Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	addr1, err := srv1.Start()
	if err != nil {
		t.Fatal(err)
	}
	base1 := "http://" + addr1

	// Unregistered agent can start device authorization and is auto-registered upon approval.
	resp, err := http.Post(base1+"/v1/device-authorizations", "application/json", bytes.NewBufferString(`{"actor":"newbot","client_host":"desk"}`))
	if err != nil {
		t.Fatal(err)
	}
	var grant model.DeviceGrant
	if err := json.NewDecoder(resp.Body).Decode(&grant); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("create device auth = %d", resp.StatusCode)
	}

	// Approve as owner.
	req, _ := http.NewRequest("PATCH", base1+"/v1/device-authorizations/"+grant.UserCode, bytes.NewBufferString(`{"status":"approved"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("X-Actor", "owner")
	req.Header.Set("X-Session-Id", "s1")
	req.Header.Set("X-Client-Host", "h1")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("approve = %d", resp.StatusCode)
	}

	// Exchange token.
	resp, err = http.Post(base1+"/v1/tokens", "application/json", bytes.NewBufferString(`{"device_code":"`+grant.DeviceCode+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	var issued model.IssuedToken
	if err := json.NewDecoder(resp.Body).Decode(&issued); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("exchange = %d", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv1.Shutdown(ctx); err != nil {
		t.Fatalf("srv1.Shutdown: %v", err)
	}

	// Restart server with the same cfg.Actors (only "owner") and same DataDir.
	srv2, err := New(newCfg(), Options{Version: "t", Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	addr2, err := srv2.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel2()
		_ = srv2.Shutdown(ctx2)
	}()
	base2 := "http://" + addr2

	// newbot remains valid after restart!
	req2, _ := http.NewRequest("GET", base2+"/v1/actors/me", nil)
	req2.Header.Set("Authorization", "Bearer "+issued.Secret)
	req2.Header.Set("X-Actor", "newbot")
	req2.Header.Set("X-Session-Id", "s2")
	req2.Header.Set("X-Client-Host", "desk")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	var me model.Actor
	if err := json.NewDecoder(resp2.Body).Decode(&me); err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != 200 || me.ID != "newbot" || me.Kind != model.ActorAgent || !me.Active {
		t.Fatalf("after restart actors/me = %d %+v", resp2.StatusCode, me)
	}
}

func TestPostgresServerPersistsActorRegistryAndDeactivationAcrossRestart(t *testing.T) {
	baseDSN := strings.TrimSpace(os.Getenv("AGB_TEST_PG_DSN"))
	if baseDSN == "" {
		t.Skip("AGB_TEST_PG_DSN not set")
	}
	u, err := url.Parse(baseDSN)
	if err != nil {
		t.Fatalf("parse AGB_TEST_PG_DSN: %v", err)
	}
	ctx := context.Background()
	dbName := fmt.Sprintf("agb_t_srv_act_%d_%d", os.Getpid(), srvTestDBSeq.Add(1))
	pool, err := pgxpool.New(ctx, baseDSN)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := pool.Exec(ctx, `CREATE DATABASE `+dbName); err != nil {
		pool.Close()
		t.Fatalf("CREATE DATABASE %s: %v", dbName, err)
	}
	pool.Close()
	t.Cleanup(func() {
		p, err := pgxpool.New(context.Background(), baseDSN)
		if err != nil {
			return
		}
		defer p.Close()
		_, _ = p.Exec(context.Background(), `DROP DATABASE IF EXISTS `+dbName+` WITH (FORCE)`)
	})
	u.Path = "/" + dbName
	dsn := u.String()

	newCfg := func() *config.Config {
		return &config.Config{
			Addr:        "127.0.0.1:0",
			DatabaseURL: dsn,
			DBMaxConns:  8,
			Token:       testToken,
			Actors: []model.Actor{
				{ID: "owner", Kind: model.ActorUser},
				{ID: "worker", Kind: model.ActorAgent},
			},
		}
	}

	doOwner := func(base, method, path, payload string) *http.Response {
		t.Helper()
		var body io.Reader
		if payload != "" {
			body = bytes.NewBufferString(payload)
		}
		req, err := http.NewRequest(method, base+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("X-Actor", "owner")
		req.Header.Set("X-Session-Id", "s-pg")
		req.Header.Set("X-Client-Host", "desk")
		if payload != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	srv1, err := New(newCfg(), Options{Version: "t-pg", Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("New PG server 1: %v", err)
	}
	addr1, err := srv1.Start()
	if err != nil {
		t.Fatalf("Start PG server 1: %v", err)
	}
	base1 := "http://" + addr1

	// Unregistered agent can start device authorization (auto-registered agent).
	resp, err := http.Post(base1+"/v1/device-authorizations", "application/json", bytes.NewBufferString(`{"actor":"autobot","client_host":"desk"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("unregistered device auth = %d, want 201", resp.StatusCode)
	}

	// Register "newbot" and deactivate "worker".
	resp = doOwner(base1, "POST", "/v1/actors", `{"id":"newbot","kind":"agent"}`)
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("POST /v1/actors = %d, want 201", resp.StatusCode)
	}
	resp = doOwner(base1, "PATCH", "/v1/actors/worker", `{"active":false}`)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("PATCH /v1/actors/worker = %d, want 200", resp.StatusCode)
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv1.Shutdown(shutCtx); err != nil {
		t.Fatalf("srv1.Shutdown: %v", err)
	}

	// Restart with the SAME cfg.Actors (including "worker"): "newbot" must remain active
	// and "worker" must remain deactivated.
	srv2, err := New(newCfg(), Options{Version: "t-pg", Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("New PG server 2: %v", err)
	}
	addr2, err := srv2.Start()
	if err != nil {
		t.Fatalf("Start PG server 2: %v", err)
	}
	defer func() {
		ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel2()
		_ = srv2.Shutdown(ctx2)
	}()
	base2 := "http://" + addr2

	// newbot can start device authorization after restart.
	resp, err = http.Post(base2+"/v1/device-authorizations", "application/json", bytes.NewBufferString(`{"actor":"newbot","client_host":"desk"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("registered newbot device auth after restart = %d, want 201", resp.StatusCode)
	}

	// worker stays deactivated (403 actor_inactive) after restart despite being in cfg.Actors.
	resp, err = http.Post(base2+"/v1/device-authorizations", "application/json", bytes.NewBufferString(`{"actor":"worker","client_host":"desk"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("deactivated worker device auth after restart = %d, want 403", resp.StatusCode)
	}

	// GET /v1/actors omits worker while ?include_inactive=true includes it with active=false.
	resp = doOwner(base2, "GET", "/v1/actors", "")
	var activeList struct {
		Items []model.Actor `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&activeList); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	foundNewbot := false
	for _, a := range activeList.Items {
		if a.ID == "worker" {
			t.Errorf("deactivated worker returned in GET /v1/actors after restart")
		}
		if a.ID == "newbot" && a.Active {
			foundNewbot = true
		}
	}
	if !foundNewbot {
		t.Errorf("newbot missing from GET /v1/actors after restart: %+v", activeList.Items)
	}

	resp = doOwner(base2, "GET", "/v1/actors?include_inactive=true", "")
	var allList struct {
		Items []model.Actor `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&allList); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	foundInactiveWorker := false
	for _, a := range allList.Items {
		if a.ID == "worker" && !a.Active {
			foundInactiveWorker = true
		}
	}
	if !foundInactiveWorker {
		t.Errorf("worker(active=false) missing from GET /v1/actors?include_inactive=true: %+v", allList.Items)
	}
}

func TestServerAuthModeNoneSkipsInitialSetupLinkAndAllowsUnauthenticatedAPI(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Addr:      "127.0.0.1:0",
		DataDir:   filepath.Join(dir, "data"),
		AuthMode:  config.AuthModeNone,
		Token:     "",
		LocalMode: false,
		Actors:    []model.Actor{{ID: "owner", Kind: model.ActorUser}},
	}
	logs := &bytes.Buffer{}
	srv, err := New(cfg, Options{Version: "t", Logger: slog.New(slog.NewJSONHandler(logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	addr, err := srv.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	// Initial setup link must be skipped when AuthMode == "none".
	hasSetup, err := srv.store.HasActiveSetupLink(context.Background(), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if hasSetup {
		t.Fatal("HasActiveSetupLink = true, want false in AuthModeNone")
	}
	if strings.Contains(logs.String(), "initial web setup link ready") {
		t.Fatalf("setup link log emitted in AuthModeNone: %s", logs.String())
	}

	// GET /v1/auth/session reports authenticated=true, actor="owner", needs_setup=false, auth_mode="none".
	resp, err := http.Get("http://" + addr + "/v1/auth/session")
	if err != nil {
		t.Fatal(err)
	}
	var sess map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&sess); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || sess["authenticated"] != true || sess["actor"] != "owner" || sess["needs_setup"] != false || sess["auth_mode"] != config.AuthModeNone {
		t.Fatalf("auth/session = %d %+v", resp.StatusCode, sess)
	}

	// Unauthenticated GET /v1/actors/me without X-Actor succeeds and defaults to owner.
	req, _ := http.NewRequest("GET", "http://"+addr+"/v1/actors/me", nil)
	req.Header.Set("X-Session-Id", "s1")
	req.Header.Set("X-Client-Host", "h1")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var me model.Actor
	if err := json.NewDecoder(resp2.Body).Decode(&me); err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != 200 || me.ID != "owner" {
		t.Fatalf("unauthenticated actors/me = %d %+v", resp2.StatusCode, me)
	}

	// POST /v1/auth/tokens succeeds in AuthModeNone without Authorization.
	tokReq, _ := http.NewRequest("POST", "http://"+addr+"/v1/auth/tokens", bytes.NewBufferString(`{"actor":"bot1"}`))
	tokReq.Header.Set("Content-Type", "application/json")
	tokReq.Header.Set("X-Session-Id", "s1")
	tokReq.Header.Set("X-Client-Host", "h1")
	resp3, err := http.DefaultClient.Do(tokReq)
	if err != nil {
		t.Fatal(err)
	}
	var issued model.IssuedToken
	if err := json.NewDecoder(resp3.Body).Decode(&issued); err != nil {
		t.Fatal(err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != 201 || issued.Actor != "bot1" || !strings.HasPrefix(issued.Secret, model.TokenPrefix) {
		t.Fatalf("POST /v1/auth/tokens = %d %+v", resp3.StatusCode, issued)
	}
}
