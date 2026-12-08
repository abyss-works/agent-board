package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/config"
	"github.com/wsk0715/agent-board/internal/model"
	"github.com/wsk0715/agent-board/internal/webauthn"
)

func TestAuthModeNoneAccessAndSession(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	e := newEnvWith(t, loginActors, func(o *Options) {
		o.AuthMode = config.AuthModeNone
		o.Token = ""
		o.LocalMode = false
		o.Now = func() time.Time { return now }
	})

	// 1. GET /v1/auth/session returns authenticated=true, primary user, needs_setup=false, auth_mode="none".
	sessRec := doRaw(e.h, "GET", "http://localhost:8420/v1/auth/session", "", nil, nil, "")
	if sessRec.Code != http.StatusOK {
		t.Fatalf("GET /v1/auth/session = %d: %s", sessRec.Code, sessRec.Body.String())
	}
	var sess map[string]any
	decodeJSON(t, sessRec, &sess)
	if sess["authenticated"] != true || sess["actor"] != "owner" || sess["needs_setup"] != false || sess["auth_mode"] != config.AuthModeNone {
		t.Fatalf("auth_mode=none session = %+v", sess)
	}

	// 2. Unauthenticated request without Authorization or X-Actor defaults to owner.
	meRec := doRaw(e.h, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"X-Session-Id":  "s-none-1",
		"X-Client-Host": "devbox",
	}, nil, "")
	if meRec.Code != http.StatusOK {
		t.Fatalf("noAuth GET /v1/actors/me = %d: %s", meRec.Code, meRec.Body.String())
	}
	var me model.Actor
	decodeJSON(t, meRec, &me)
	if me.ID != "owner" || me.Kind != model.ActorUser {
		t.Fatalf("noAuth default actor = %+v, want owner", me)
	}

	// 3. Unauthenticated request with empty X-Actor also defaults to owner.
	meEmptyRec := doRaw(e.h, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"X-Actor":       "",
		"X-Session-Id":  "s-none-2",
		"X-Client-Host": "devbox",
	}, nil, "")
	if meEmptyRec.Code != http.StatusOK {
		t.Fatalf("noAuth empty X-Actor /v1/actors/me = %d: %s", meEmptyRec.Code, meEmptyRec.Body.String())
	}

	// 4. Unauthenticated request with unregistered X-Actor auto-registers it as agent.
	botRec := doRaw(e.h, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"X-Actor":       "autobots",
		"X-Session-Id":  "s-none-3",
		"X-Client-Host": "devbox",
	}, nil, "")
	if botRec.Code != http.StatusOK {
		t.Fatalf("noAuth unregistered X-Actor = %d: %s", botRec.Code, botRec.Body.String())
	}
	var bot model.Actor
	decodeJSON(t, botRec, &bot)
	if bot.ID != "autobots" || bot.Kind != model.ActorAgent || !bot.Active {
		t.Fatalf("auto-registered bot = %+v", bot)
	}

	// 5. Invalid bearer token still falls back to noAuth instead of 401.
	badTokRec := doRaw(e.h, "GET", "http://localhost:8420/v1/actors/me", "", map[string]string{
		"Authorization": "Bearer unknown-secret",
		"X-Actor":       "claude",
		"X-Session-Id":  "s-none-4",
		"X-Client-Host": "devbox",
	}, nil, "")
	if badTokRec.Code != http.StatusOK {
		t.Fatalf("noAuth with unknown bearer = %d: %s", badTokRec.Code, badTokRec.Body.String())
	}

	// 6. DELETE /v1/tokens/current in noAuth without actor token returns 403 shared_token.
	wantErr(t, doRaw(e.h, "DELETE", "http://localhost:8420/v1/tokens/current", "", map[string]string{
		"X-Session-Id":  "s-none-5",
		"X-Client-Host": "devbox",
	}, nil, ""), http.StatusForbidden, "forbidden", "shared_token")

	// 7. Default auth_mode reports "required" on GET /v1/auth/session.
	eReq := newEnvWith(t, loginActors, nil)
	reqSessRec := doRaw(eReq.h, "GET", "http://localhost:8420/v1/auth/session", "", nil, nil, "")
	if reqSessRec.Code != http.StatusOK {
		t.Fatalf("required GET /v1/auth/session = %d: %s", reqSessRec.Code, reqSessRec.Body.String())
	}
	var reqSess map[string]any
	decodeJSON(t, reqSessRec, &reqSess)
	if reqSess["auth_mode"] != config.AuthModeRequired || reqSess["authenticated"] != false {
		t.Fatalf("required session = %+v", reqSess)
	}
}

func TestSingleTokenMultipleActorsAndAutoRegistration(t *testing.T) {
	e := newEnvWith(t, loginActors, nil)
	claudeTok := e.login(t, "claude", "desk", "owner")

	// 1. Shared token can act as owner, claude, or brand-new worker1.
	for _, tc := range []struct {
		actor    string
		wantKind model.ActorKind
	}{
		{"owner", model.ActorUser},
		{"claude", model.ActorAgent},
		{"worker1", model.ActorAgent},
	} {
		rec := e.do(t, "GET", "/v1/actors/me", "", map[string]string{
			"Authorization": "Bearer " + testToken,
			"X-Actor":       tc.actor,
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("shared token as %s = %d: %s", tc.actor, rec.Code, rec.Body.String())
		}
		var me model.Actor
		decodeJSON(t, rec, &me)
		if me.ID != tc.actor || me.Kind != tc.wantKind {
			t.Fatalf("shared token as %s -> %+v", tc.actor, me)
		}
	}

	// 2. Single issued actor token can act as any X-Actor including unregistered worker2.
	for _, actor := range []string{"owner", "codex", "worker2"} {
		rec := e.do(t, "GET", "/v1/actors/me", "", withToken(claudeTok.Secret, actor))
		if rec.Code != http.StatusOK {
			t.Fatalf("claude token as %s = %d: %s", actor, rec.Code, rec.Body.String())
		}
		var me model.Actor
		decodeJSON(t, rec, &me)
		if me.ID != actor {
			t.Fatalf("claude token as %s -> %+v", actor, me)
		}
	}

	// 3. Concurrent first-seen requests for the same unregistered actor all succeed.
	const workers = 8
	start := make(chan struct{})
	codes := make([]int, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			req := httptest.NewRequest("GET", "/v1/actors/me", nil)
			req.Header.Set("Authorization", "Bearer "+claudeTok.Secret)
			req.Header.Set("X-Actor", "raceauto")
			req.Header.Set("X-Session-Id", fmt.Sprintf("s-auto-%d", idx))
			req.Header.Set("X-Client-Host", "desk")
			rec := httptest.NewRecorder()
			e.h.ServeHTTP(rec, req)
			codes[idx] = rec.Code
		}(i)
	}
	close(start)
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Fatalf("concurrent auto-register worker %d status = %d, want 200", i, c)
		}
	}

	// 4. Explicit deactivation still blocks the actor with 403 actor_inactive.
	if rec := e.do(t, "PATCH", "/v1/actors/worker1", `{"active":false}`, map[string]string{"X-Actor": "owner"}); rec.Code != http.StatusOK {
		t.Fatalf("deactivate worker1 = %d: %s", rec.Code, rec.Body.String())
	}
	wantErr(t, e.do(t, "GET", "/v1/actors/me", "", map[string]string{
		"Authorization": "Bearer " + testToken,
		"X-Actor":       "worker1",
	}), http.StatusForbidden, "forbidden", model.ReasonActorInactive)
	wantErr(t, e.do(t, "GET", "/v1/actors/me", "", withToken(claudeTok.Secret, "worker1")),
		http.StatusForbidden, "forbidden", model.ReasonActorInactive)
}

func TestTraceUserIDAndXUserHeader(t *testing.T) {
	e := newEnvWith(t, loginActors, nil)
	claudeTok := e.login(t, "claude", "desk", "boss")

	h := &handler{
		opts:   Options{Token: testToken, Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))},
		actors: map[string]model.Actor{},
		store:  e.st,
	}
	for _, a := range loginActors {
		a.Active = true
		h.upsertCachedActor(a)
	}

	var gotTrace model.Trace
	probe := h.auth(h.trace(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTrace = TraceFrom(r.Context())
		w.WriteHeader(http.StatusOK)
	})))

	run := func(hdr map[string]string) *httptest.ResponseRecorder {
		gotTrace = model.Trace{}
		req := httptest.NewRequest("GET", "/v1/probe", nil)
		req.Header.Set("X-Session-Id", "s-trace")
		req.Header.Set("X-Client-Host", "desk")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		probe.ServeHTTP(rec, req)
		return rec
	}

	// 1. Explicit X-User overrides default and auto-registers unknown user actor in DB.
	rec := run(map[string]string{
		"Authorization": "Bearer " + claudeTok.Secret,
		"X-Actor":       "claude",
		"X-User":        "alice",
	})
	if rec.Code != http.StatusOK || gotTrace.UserID != "alice" || gotTrace.Actor != "claude" {
		t.Fatalf("explicit X-User = %d trace=%+v", rec.Code, gotTrace)
	}
	if a, ok := h.actor("alice"); !ok || a.Kind != model.ActorUser || !a.Active {
		t.Fatalf("auto-registered X-User actor = (%+v, %v), want active user", a, ok)
	}
	persisted, err := e.st.ListActors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	foundAlice := false
	for _, a := range persisted {
		if a.ID == "alice" && a.Kind == model.ActorUser {
			foundAlice = true
		}
	}
	if !foundAlice {
		t.Fatalf("alice not persisted in DB: %+v", persisted)
	}

	// 2. Shared token with agent X-Actor defaults UserID to primaryUserActor ("owner").
	rec = run(map[string]string{
		"Authorization": "Bearer " + testToken,
		"X-Actor":       "claude",
	})
	if rec.Code != http.StatusOK || gotTrace.UserID != "owner" {
		t.Fatalf("shared token agent X-Actor = %d trace=%+v, want UserID=owner", rec.Code, gotTrace)
	}

	// 3. Shared token with user X-Actor uses that user.
	rec = run(map[string]string{
		"Authorization": "Bearer " + testToken,
		"X-Actor":       "boss",
	})
	if rec.Code != http.StatusOK || gotTrace.UserID != "boss" {
		t.Fatalf("shared token user X-Actor = %d trace=%+v, want UserID=boss", rec.Code, gotTrace)
	}

	// 4. Issued token without X-User uses token's CreatedBy ("boss") even when X-Actor is different.
	rec = run(map[string]string{
		"Authorization": "Bearer " + claudeTok.Secret,
		"X-Actor":       "worker9",
	})
	if rec.Code != http.StatusOK || gotTrace.UserID != "boss" || gotTrace.Actor != "worker9" {
		t.Fatalf("issued token different X-Actor = %d trace=%+v, want Actor=worker9 UserID=boss", rec.Code, gotTrace)
	}

	// 5. Invalid and duplicate X-User headers are rejected with 400.
	wantErr(t, run(map[string]string{
		"Authorization": "Bearer " + testToken,
		"X-Actor":       "owner",
		"X-User":        "Bad_User",
	}), http.StatusBadRequest, "bad_request", "invalid_header")

	dupReq := httptest.NewRequest("GET", "/v1/probe", nil)
	dupReq.Header.Set("Authorization", "Bearer "+testToken)
	dupReq.Header.Set("X-Actor", "owner")
	dupReq.Header.Add("X-User", "owner")
	dupReq.Header.Add("X-User", "boss")
	dupReq.Header.Set("X-Session-Id", "s-dup")
	dupReq.Header.Set("X-Client-Host", "desk")
	dupRec := httptest.NewRecorder()
	probe.ServeHTTP(dupRec, dupReq)
	wantErr(t, dupRec, http.StatusBadRequest, "bad_request", "duplicate_header")
}

func TestDirectAuthTokenIssuance(t *testing.T) {
	e := newEnvWith(t, loginActors, nil)

	// 1. POST /v1/auth/tokens MUST require authentication (401 without credentials).
	wantErr(t, e.anon(t, "POST", "/v1/auth/tokens", `{}`), http.StatusUnauthorized, "unauthorized", "")

	// 2. Wrong method returns 405 with Allow: POST.
	m405 := e.do(t, "GET", "/v1/auth/tokens", "", map[string]string{"X-Actor": "owner"})
	wantErr(t, m405, http.StatusMethodNotAllowed, "method_not_allowed", "")
	if m405.Header().Get("Allow") != "POST" {
		t.Fatalf("GET /v1/auth/tokens Allow = %q, want POST", m405.Header().Get("Allow"))
	}

	// 3. Empty body defaults actor to primaryUserActor ("owner") and client_host to X-Client-Host.
	rec := e.do(t, "POST", "/v1/auth/tokens", `{}`, map[string]string{
		"X-Actor":       "owner",
		"X-Client-Host": "my-mac",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /v1/auth/tokens empty body = %d: %s", rec.Code, rec.Body.String())
	}
	var defTok model.IssuedToken
	decodeJSON(t, rec, &defTok)
	if !strings.HasPrefix(defTok.Secret, model.TokenPrefix) || len(defTok.Secret) != len(model.TokenPrefix)+48 {
		t.Fatalf("unexpected secret format: %q", defTok.Secret)
	}
	if defTok.Actor != "owner" || defTok.ClientHost != "my-mac" || defTok.CreatedBy != "owner" {
		t.Fatalf("default direct token = %+v", defTok)
	}

	// 4. Explicit unregistered actor is auto-registered and issued token works across actors.
	rec = e.do(t, "POST", "/v1/auth/tokens", `{"actor":"cibot","client_host":"runner-1"}`, withToken(defTok.Secret, "claude"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /v1/auth/tokens explicit = %d: %s", rec.Code, rec.Body.String())
	}
	var ciTok model.IssuedToken
	decodeJSON(t, rec, &ciTok)
	if ciTok.Actor != "cibot" || ciTok.ClientHost != "runner-1" || ciTok.CreatedBy != "owner" {
		t.Fatalf("ciTok = %+v", ciTok)
	}
	if meRec := e.do(t, "GET", "/v1/actors/me", "", withToken(ciTok.Secret, "anybot")); meRec.Code != http.StatusOK {
		t.Fatalf("direct token as anybot = %d: %s", meRec.Code, meRec.Body.String())
	}

	// 5. Invalid actor/client_host format -> 422; deactivated actor -> 403 actor_inactive.
	wantErr(t, e.do(t, "POST", "/v1/auth/tokens", `{"actor":"Bad_Actor"}`, map[string]string{"X-Actor": "owner"}),
		http.StatusUnprocessableEntity, "validation_failed", "")
	ebHost := wantErr(t, e.do(t, "POST", "/v1/auth/tokens", `{"actor":"badhostbot","client_host":"-bad-"}`, map[string]string{"X-Actor": "owner"}),
		http.StatusUnprocessableEntity, "validation_failed", "invalid_value")
	if ebHost.Error.Details[0].Field != "client_host" {
		t.Fatalf("invalid client_host details = %+v, want field=client_host", ebHost.Error.Details)
	}
	wantErr(t, e.do(t, "POST", "/v1/auth/tokens", `{"client_host":"   "}`, map[string]string{"X-Actor": "owner"}),
		http.StatusUnprocessableEntity, "validation_failed", "invalid_value")
	persistedAfterBadHost, err := e.st.ListActors(t.Context())
	if err != nil {
		t.Fatalf("ListActors: %v", err)
	}
	for _, a := range persistedAfterBadHost {
		if a.ID == "badhostbot" {
			t.Fatalf("actor badhostbot must not be auto-registered when client_host validation fails")
		}
	}
	if r := e.do(t, "PATCH", "/v1/actors/cibot", `{"active":false}`, map[string]string{"X-Actor": "owner"}); r.Code != http.StatusOK {
		t.Fatalf("deactivate cibot = %d", r.Code)
	}
	wantErr(t, e.do(t, "POST", "/v1/auth/tokens", `{"actor":"cibot"}`, map[string]string{"X-Actor": "owner"}),
		http.StatusForbidden, "forbidden", model.ReasonActorInactive)

	// 6. AuthModeNone allows POST /v1/auth/tokens without credentials.
	eNone := newEnvWith(t, loginActors, func(o *Options) {
		o.AuthMode = config.AuthModeNone
		o.Token = ""
	})
	noneRec := doRaw(eNone.h, "POST", "http://localhost:8420/v1/auth/tokens", `{"actor":"localbot"}`, map[string]string{
		"X-Session-Id":  "s-none",
		"X-Client-Host": "laptop",
	}, nil, "")
	if noneRec.Code != http.StatusCreated {
		t.Fatalf("auth_mode=none POST /v1/auth/tokens = %d: %s", noneRec.Code, noneRec.Body.String())
	}
}

func TestNonUserCredentialsCanManageAndApproveDevice(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	e := newEnvWith(t, loginActors, func(o *Options) {
		o.Now = func() time.Time { return now }
	})
	claudeTok := e.login(t, "claude", "desk", "boss")

	// Seed a passkey for owner so owner is already onboarded.
	if _, err := e.st.CreatePasskey(t.Context(), model.PasskeyInput{
		Actor:        "owner",
		CredentialID: "owner-cred-direct",
		Alg:          webauthn.AlgES256,
		PublicKeyDER: []byte{0x01, 0x02, 0x03},
		SignCount:    1,
		Name:         "Owner Key",
		Now:          now,
	}); err != nil {
		t.Fatalf("seed passkey: %v", err)
	}

	// 1. Agent token can issue login link with empty actor (defaults to primary user "owner"), even when onboarded.
	linkRec := e.do(t, "POST", "/v1/auth/links", `{}`, withToken(claudeTok.Secret, "claude"))
	if linkRec.Code != http.StatusCreated {
		t.Fatalf("agent POST /v1/auth/links {} = %d: %s", linkRec.Code, linkRec.Body.String())
	}
	var linkBody struct {
		Actor string `json:"actor"`
	}
	decodeJSON(t, linkRec, &linkBody)
	if linkBody.Actor != "owner" {
		t.Fatalf("agent empty-actor link target = %q, want owner", linkBody.Actor)
	}

	// 2. Device authorization succeeds for user actor ("owner") and unregistered actor ("devbot"),
	// and agent approval attributes created_by to Trace.UserID ("boss").
	for _, target := range []string{"owner", "devbot"} {
		g := e.startLogin(t, target, "laptop")
		appRec := e.do(t, "PATCH", "/v1/device-authorizations/"+g.UserCode, `{"status":"approved"}`, withToken(claudeTok.Secret, "claude"))
		if appRec.Code != http.StatusOK {
			t.Fatalf("approve %s by agent token = %d: %s", target, appRec.Code, appRec.Body.String())
		}
		exRec := e.exchange(t, g.DeviceCode)
		if exRec.Code != http.StatusCreated {
			t.Fatalf("exchange %s = %d: %s", target, exRec.Code, exRec.Body.String())
		}
		var issued model.IssuedToken
		decodeJSON(t, exRec, &issued)
		if issued.Actor != target || issued.CreatedBy != "boss" {
			t.Fatalf("issued token for %s = %+v, want CreatedBy=boss", target, issued)
		}
	}
}
