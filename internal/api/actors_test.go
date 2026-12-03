package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wsk0715/agent-board/internal/model"
	"github.com/wsk0715/agent-board/internal/store"
	pgstore "github.com/wsk0715/agent-board/internal/store/pg"
)

type actorTestHarness struct {
	h      http.Handler
	pg     *pgstore.Store
	sqlite *store.Store
	do     func(t *testing.T, method, target, body string, headers map[string]string) *httptest.ResponseRecorder
}

func newSQLiteActorHarness(t *testing.T) *actorTestHarness {
	t.Helper()
	actors := []model.Actor{
		{ID: "owner", Kind: model.ActorUser},
		{ID: "boss", Kind: model.ActorUser},
		{ID: "system", Kind: model.ActorAgent},
		{ID: "claude", Kind: model.ActorAgent},
		{ID: "codex", Kind: model.ActorAgent},
	}
	e := newEnvWith(t, actors, nil)
	return &actorTestHarness{
		h:      e.h,
		sqlite: e.st,
		do:     e.do,
	}
}

func newPGActorHarness(t *testing.T) *actorTestHarness {
	t.Helper()
	baseDSN := strings.TrimSpace(os.Getenv("AGB_TEST_PG_DSN"))
	if baseDSN == "" {
		t.Skip("AGB_TEST_PG_DSN not set")
	}
	u, err := url.Parse(baseDSN)
	if err != nil {
		t.Fatalf("parse AGB_TEST_PG_DSN: %v", err)
	}
	ctx := context.Background()
	dbName := fmt.Sprintf("agb_t_api_act_%d_%d", os.Getpid(), apiTestDBSeq.Add(1))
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

	pgs, err := pgstore.Open(ctx, u.String(), 8)
	if err != nil {
		t.Fatalf("pgstore.Open: %v", err)
	}
	t.Cleanup(func() { _ = pgs.Close() })

	if err := pgs.EnsureActors(ctx, []model.Actor{
		{ID: "owner", Kind: model.ActorUser},
		{ID: "boss", Kind: model.ActorUser},
	}); err != nil {
		t.Fatalf("EnsureActors: %v", err)
	}
	persisted, err := pgs.ListActors(ctx)
	if err != nil {
		t.Fatalf("ListActors: %v", err)
	}
	h := New(Options{
		Token:   testToken,
		Actors:  persisted,
		Version: "test",
		Logger:  slog.New(slog.NewJSONHandler(io.Discard, nil)),
		PGStore: pgs,
	})
	t.Cleanup(func() {
		if c, ok := h.(io.Closer); ok {
			_ = c.Close()
		}
	})

	doFn := func(t *testing.T, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, target, rd)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		good := map[string]string{
			"Authorization": "Bearer " + testToken,
			"X-Actor":       "owner",
			"X-Session-Id":  "sess-1",
			"X-Client-Host": "test-host",
		}
		for k, v := range headers {
			good[k] = v
		}
		for k, v := range good {
			if v != "-" {
				req.Header.Set(k, v)
			}
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	return &actorTestHarness{h: h, pg: pgs, do: doFn}
}

func (a *actorTestHarness) issueAgentToken(t *testing.T, actor, host, approver string) model.IssuedToken {
	t.Helper()
	rec := a.do(t, "POST", "/v1/device-authorizations", fmt.Sprintf(`{"actor":%q,"client_host":%q}`, actor, host), noCredentials)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create device auth for %s: %d %s", actor, rec.Code, rec.Body.String())
	}
	var grant model.DeviceGrant
	decodeJSON(t, rec, &grant)

	rec = a.do(t, "PATCH", "/v1/device-authorizations/"+grant.UserCode, `{"status":"approved"}`, map[string]string{
		"Authorization": "Bearer " + testToken,
		"X-Actor":       approver,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("approve device auth for %s: %d %s", actor, rec.Code, rec.Body.String())
	}

	rec = a.do(t, "POST", "/v1/tokens", fmt.Sprintf(`{"device_code":%q}`, grant.DeviceCode), noCredentials)
	if rec.Code != http.StatusCreated {
		t.Fatalf("exchange token for %s: %d %s", actor, rec.Code, rec.Body.String())
	}
	var tok model.IssuedToken
	decodeJSON(t, rec, &tok)
	return tok
}

func TestActorRegistryCRUDAndFiltering(t *testing.T) {
	backends := []struct {
		name string
		make func(*testing.T) *actorTestHarness
	}{
		{"SQLite", newSQLiteActorHarness},
		{"PostgreSQL", newPGActorHarness},
	}

	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			a := b.make(t)
			ownerHdr := map[string]string{"Authorization": "Bearer " + testToken, "X-Actor": "owner"}
			claudeTok := a.issueAgentToken(t, "claude", "desk", "owner")
			agentHdr := withToken(claudeTok.Secret, "claude")

			// 1. POST /v1/actors registers user and agent actors.
			rec := a.do(t, "POST", "/v1/actors", `{"id":"alice","kind":"user"}`, ownerHdr)
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /v1/actors (user) = %d %s", rec.Code, rec.Body.String())
			}
			var alice model.Actor
			decodeJSON(t, rec, &alice)
			if alice.ID != "alice" || alice.Kind != model.ActorUser || !alice.Active {
				t.Fatalf("alice = %+v", alice)
			}

			rec = a.do(t, "POST", "/v1/actors", `{"id":"bot1","kind":"agent"}`, ownerHdr)
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST /v1/actors (agent) = %d %s", rec.Code, rec.Body.String())
			}
			var bot1 model.Actor
			decodeJSON(t, rec, &bot1)
			if bot1.ID != "bot1" || bot1.Kind != model.ActorAgent || !bot1.Active {
				t.Fatalf("bot1 = %+v", bot1)
			}

			// Immediately usable without restart.
			if rec := a.do(t, "GET", "/v1/actors/me", "", map[string]string{"Authorization": "Bearer " + testToken, "X-Actor": "alice"}); rec.Code != http.StatusOK {
				t.Fatalf("alice GET /v1/actors/me = %d %s", rec.Code, rec.Body.String())
			}
			botTok := a.issueAgentToken(t, "bot1", "desk", "alice")
			if botTok.Actor != "bot1" || botTok.CreatedBy != "alice" {
				t.Fatalf("bot1 token = %+v", botTok)
			}

			// 2. Duplicate ID -> 409 conflict (duplicate_key).
			wantErr(t, a.do(t, "POST", "/v1/actors", `{"id":"bot1","kind":"agent"}`, ownerHdr), http.StatusConflict, "conflict", "duplicate_key")
			wantErr(t, a.do(t, "POST", "/v1/actors", `{"id":"claude","kind":"agent"}`, ownerHdr), http.StatusConflict, "conflict", "duplicate_key")

			// 3. Non-user caller -> 403 forbidden (user_only).
			wantErr(t, a.do(t, "POST", "/v1/actors", `{"id":"bot2","kind":"agent"}`, agentHdr), http.StatusForbidden, "forbidden", "user_only")

			// 4. Validation & unknown fields on POST /v1/actors.
			for name, payload := range map[string]string{
				"empty id":      `{"id":"","kind":"agent"}`,
				"bad id case":   `{"id":"BadBot","kind":"agent"}`,
				"bad id hyphen": `{"id":"bad-bot","kind":"agent"}`,
				"long id":       fmt.Sprintf(`{"id":%q,"kind":"agent"}`, strings.Repeat("a", 33)),
				"bad kind":      `{"id":"bot2","kind":"robot"}`,
				"missing both":  `{}`,
			} {
				rec := a.do(t, "POST", "/v1/actors", payload, ownerHdr)
				wantErr(t, rec, http.StatusUnprocessableEntity, "validation_failed", "")
				_ = name
			}
			wantErr(t, a.do(t, "POST", "/v1/actors", `{"id":"bot2","kind":"agent","extra":true}`, ownerHdr), http.StatusBadRequest, "bad_request", "unknown_field")

			// 5. PATCH /v1/actors/{id}: deactivate, check GET filtering, reactivate.
			rec = a.do(t, "PATCH", "/v1/actors/bot1", `{"active":false}`, ownerHdr)
			if rec.Code != http.StatusOK {
				t.Fatalf("PATCH deactivate bot1 = %d %s", rec.Code, rec.Body.String())
			}
			var off model.Actor
			decodeJSON(t, rec, &off)
			if off.ID != "bot1" || off.Active || off.UpdatedBy == nil || *off.UpdatedBy != "owner" {
				t.Fatalf("deactivated bot1 = %+v", off)
			}

			// Default GET /v1/actors omits inactive bot1.
			var activeList struct {
				Items []model.Actor `json:"items"`
			}
			decodeJSON(t, a.do(t, "GET", "/v1/actors", "", ownerHdr), &activeList)
			for _, it := range activeList.Items {
				if it.ID == "bot1" {
					t.Errorf("GET /v1/actors returned inactive bot1")
				}
				if !it.Active {
					t.Errorf("GET /v1/actors returned inactive actor %+v", it)
				}
			}
			// Explicit ?include_inactive=false also omits bot1.
			var explicitActiveList struct {
				Items []model.Actor `json:"items"`
			}
			decodeJSON(t, a.do(t, "GET", "/v1/actors?include_inactive=false", "", ownerHdr), &explicitActiveList)
			for _, it := range explicitActiveList.Items {
				if it.ID == "bot1" {
					t.Errorf("GET /v1/actors?include_inactive=false returned inactive bot1")
				}
			}

			// ?include_inactive=true includes bot1 with active=false.
			var allList struct {
				Items []model.Actor `json:"items"`
			}
			decodeJSON(t, a.do(t, "GET", "/v1/actors?include_inactive=true", "", ownerHdr), &allList)
			foundBot := false
			for _, it := range allList.Items {
				if it.ID == "bot1" {
					foundBot = true
					if it.Active {
						t.Errorf("include_inactive=true returned bot1 active=true, want false")
					}
				}
			}
			if !foundBot {
				t.Errorf("include_inactive=true missing bot1: %+v", allList.Items)
			}

			// Invalid query params on GET /v1/actors -> 400.
			wantErr(t, a.do(t, "GET", "/v1/actors?include_inactive=yes", "", ownerHdr), http.StatusBadRequest, "bad_request", "invalid_query")
			wantErr(t, a.do(t, "GET", "/v1/actors?unknown=1", "", ownerHdr), http.StatusBadRequest, "bad_request", "invalid_query")

			// Verify PG persistence when PG store is present.
			if a.pg != nil {
				gotDB, err := a.pg.GetActor(context.Background(), "bot1")
				if err != nil {
					t.Fatalf("pg.GetActor(bot1): %v", err)
				}
				if gotDB.Active {
					t.Fatalf("pg bot1.Active = true, want false")
				}
			}

			// Reactivate bot1.
			rec = a.do(t, "PATCH", "/v1/actors/bot1", `{"active":true}`, ownerHdr)
			if rec.Code != http.StatusOK {
				t.Fatalf("PATCH reactivate bot1 = %d %s", rec.Code, rec.Body.String())
			}
			var on model.Actor
			decodeJSON(t, rec, &on)
			if !on.Active {
				t.Fatalf("reactivated bot1 = %+v", on)
			}

			// 6. Protected deactivation: self and "system" -> 409 conflict (protected).
			eb := wantErr(t, a.do(t, "PATCH", "/v1/actors/owner", `{"active":false}`, ownerHdr), http.StatusConflict, "conflict", model.ReasonProtected)
			if eb.Error.Details[0].Field != "actor" {
				t.Errorf("self protected details = %+v", eb.Error.Details)
			}
			eb = wantErr(t, a.do(t, "PATCH", "/v1/actors/system", `{"active":false}`, ownerHdr), http.StatusConflict, "conflict", model.ReasonProtected)
			if eb.Error.Details[0].Field != "actor" {
				t.Errorf("system protected details = %+v", eb.Error.Details)
			}
			// Re-affirming self active=true is allowed.
			if rec := a.do(t, "PATCH", "/v1/actors/owner", `{"active":true}`, ownerHdr); rec.Code != http.StatusOK {
				t.Errorf("PATCH self active=true = %d %s", rec.Code, rec.Body.String())
			}

			// 7. Missing actor -> 404, non-user -> 403, bad payloads -> 422/400.
			wantErr(t, a.do(t, "PATCH", "/v1/actors/ghost", `{"active":false}`, ownerHdr), http.StatusNotFound, "not_found", "")
			wantErr(t, a.do(t, "PATCH", "/v1/actors/bot1", `{"active":false}`, agentHdr), http.StatusForbidden, "forbidden", "user_only")
			wantErr(t, a.do(t, "PATCH", "/v1/actors/bot1", `{}`, ownerHdr), http.StatusUnprocessableEntity, "validation_failed", "")
			wantErr(t, a.do(t, "PATCH", "/v1/actors/bot1", `{"active":null}`, ownerHdr), http.StatusUnprocessableEntity, "validation_failed", "")
			wantErr(t, a.do(t, "PATCH", "/v1/actors/bot1", `{"active":false,"extra":1}`, ownerHdr), http.StatusBadRequest, "bad_request", "unknown_field")
			wantErr(t, a.do(t, "PATCH", "/v1/actors/bot1", `{"active":"false"}`, ownerHdr), http.StatusBadRequest, "bad_request", "type_mismatch")

			// 8. Method not allowed on /v1/actors and /v1/actors/{id}.
			rec = a.do(t, "DELETE", "/v1/actors", "", ownerHdr)
			wantErr(t, rec, http.StatusMethodNotAllowed, "method_not_allowed", "")
			if rec.Header().Get("Allow") != "GET, POST" {
				t.Errorf("DELETE /v1/actors Allow = %q, want GET, POST", rec.Header().Get("Allow"))
			}
			rec = a.do(t, "DELETE", "/v1/actors/bot1", "", ownerHdr)
			wantErr(t, rec, http.StatusMethodNotAllowed, "method_not_allowed", "")
			if rec.Header().Get("Allow") != "PATCH" {
				t.Errorf("DELETE /v1/actors/bot1 Allow = %q, want PATCH", rec.Header().Get("Allow"))
			}
		})
	}
}

func TestUnregisteredAndInactiveActorBlocking(t *testing.T) {
	backends := []struct {
		name string
		make func(*testing.T) *actorTestHarness
	}{
		{"SQLite", newSQLiteActorHarness},
		{"PostgreSQL", newPGActorHarness},
	}

	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			a := b.make(t)
			ownerHdr := map[string]string{"Authorization": "Bearer " + testToken, "X-Actor": "owner"}

			// 1. Unregistered X-Actor -> 422 validation_failed (actor_not_registered).
			eb := wantErr(t, a.do(t, "GET", "/v1/actors/me", "", map[string]string{
				"Authorization": "Bearer " + testToken,
				"X-Actor":       "unregbot",
			}), http.StatusUnprocessableEntity, "validation_failed", model.ReasonActorNotRegistered)
			if eb.Error.Details[0].Field != "actor" {
				t.Errorf("unregistered X-Actor details = %+v", eb.Error.Details)
			}

			// 2. Unregistered actor on POST /v1/device-authorizations -> 422 (actor_not_registered).
			eb = wantErr(t, a.do(t, "POST", "/v1/device-authorizations", `{"actor":"unregbot","client_host":"desk"}`, noCredentials),
				http.StatusUnprocessableEntity, "validation_failed", model.ReasonActorNotRegistered)
			if eb.Error.Details[0].Field != "actor" {
				t.Errorf("unregistered device auth details = %+v", eb.Error.Details)
			}

			// 3. Inactive agent with existing token is blocked on API requests (403 actor_inactive).
			claudeTok := a.issueAgentToken(t, "claude", "desk", "owner")
			if rec := a.do(t, "GET", "/v1/actors/me", "", withToken(claudeTok.Secret, "claude")); rec.Code != http.StatusOK {
				t.Fatalf("active claude /v1/actors/me = %d %s", rec.Code, rec.Body.String())
			}
			// Create a pending device authorization BEFORE deactivating claude.
			pendingRec := a.do(t, "POST", "/v1/device-authorizations", `{"actor":"claude","client_host":"laptop"}`, noCredentials)
			if pendingRec.Code != http.StatusCreated {
				t.Fatalf("pending device auth = %d %s", pendingRec.Code, pendingRec.Body.String())
			}
			var pendingGrant model.DeviceGrant
			decodeJSON(t, pendingRec, &pendingGrant)

			// Deactivate claude.
			if rec := a.do(t, "PATCH", "/v1/actors/claude", `{"active":false}`, ownerHdr); rec.Code != http.StatusOK {
				t.Fatalf("deactivate claude = %d %s", rec.Code, rec.Body.String())
			}

			// Normal endpoint -> 403 forbidden (actor_inactive).
			eb = wantErr(t, a.do(t, "GET", "/v1/actors/me", "", withToken(claudeTok.Secret, "claude")),
				http.StatusForbidden, "forbidden", model.ReasonActorInactive)
			if eb.Error.Details[0].Field != "actor" {
				t.Errorf("inactive agent X-Actor details = %+v", eb.Error.Details)
			}

			// New device authorization -> 403 forbidden (actor_inactive).
			eb = wantErr(t, a.do(t, "POST", "/v1/device-authorizations", `{"actor":"claude","client_host":"desk2"}`, noCredentials),
				http.StatusForbidden, "forbidden", model.ReasonActorInactive)
			if eb.Error.Details[0].Field != "actor" {
				t.Errorf("inactive device auth details = %+v", eb.Error.Details)
			}

			// Approving previously-pending device authorization for deactivated actor -> 403 forbidden (actor_inactive).
			eb = wantErr(t, a.do(t, "PATCH", "/v1/device-authorizations/"+pendingGrant.UserCode, `{"status":"approved"}`, ownerHdr),
				http.StatusForbidden, "forbidden", model.ReasonActorInactive)
			if eb.Error.Details[0].Field != "actor" {
				t.Errorf("approve inactive device auth details = %+v", eb.Error.Details)
			}

			// Deactivate another user ("boss") -> shared token with X-Actor: boss gets 403 actor_inactive.
			if rec := a.do(t, "PATCH", "/v1/actors/boss", `{"active":false}`, ownerHdr); rec.Code != http.StatusOK {
				t.Fatalf("deactivate boss = %d %s", rec.Code, rec.Body.String())
			}
			wantErr(t, a.do(t, "GET", "/v1/actors/me", "", map[string]string{
				"Authorization": "Bearer " + testToken,
				"X-Actor":       "boss",
			}), http.StatusForbidden, "forbidden", model.ReasonActorInactive)

			// Reactivating claude restores both normal API access and approval of the still-pending request.
			if rec := a.do(t, "PATCH", "/v1/actors/claude", `{"active":true}`, ownerHdr); rec.Code != http.StatusOK {
				t.Fatalf("reactivate claude = %d %s", rec.Code, rec.Body.String())
			}
			if rec := a.do(t, "GET", "/v1/actors/me", "", withToken(claudeTok.Secret, "claude")); rec.Code != http.StatusOK {
				t.Fatalf("reactivated claude /v1/actors/me = %d %s", rec.Code, rec.Body.String())
			}
			if rec := a.do(t, "PATCH", "/v1/device-authorizations/"+pendingGrant.UserCode, `{"status":"approved"}`, ownerHdr); rec.Code != http.StatusOK {
				t.Fatalf("approve after reactivate = %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestStartupPreservesExplicitInactiveActorsFromPG(t *testing.T) {
	a := newPGActorHarness(t)
	ctx := context.Background()

	// Deactivate codex in DB before constructing a fresh handler (simulating restart).
	if _, err := a.pg.SetActorActive(ctx, "codex", false, "owner"); err != nil {
		t.Fatalf("SetActorActive(codex, false): %v", err)
	}
	persisted, err := a.pg.ListActors(ctx)
	if err != nil {
		t.Fatalf("ListActors: %v", err)
	}
	h2 := New(Options{
		Token:   testToken,
		Actors:  persisted,
		Version: "test",
		Logger:  slog.New(slog.NewJSONHandler(io.Discard, nil)),
		PGStore: a.pg,
	})
	t.Cleanup(func() {
		if c, ok := h2.(io.Closer); ok {
			_ = c.Close()
		}
	})

	// codex must remain blocked on device-authorizations after restart.
	req := httptest.NewRequest("POST", "/v1/device-authorizations", strings.NewReader(`{"actor":"codex","client_host":"desk"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h2.ServeHTTP(rec, req)
	wantErr(t, rec, http.StatusForbidden, "forbidden", model.ReasonActorInactive)

	// Default GET /v1/actors omits codex, while ?include_inactive=true includes it.
	req2 := httptest.NewRequest("GET", "/v1/actors", nil)
	req2.Header.Set("Authorization", "Bearer "+testToken)
	req2.Header.Set("X-Actor", "owner")
	req2.Header.Set("X-Session-Id", "s1")
	req2.Header.Set("X-Client-Host", "desk")
	rec2 := httptest.NewRecorder()
	h2.ServeHTTP(rec2, req2)
	var list struct {
		Items []model.Actor `json:"items"`
	}
	decodeJSON(t, rec2, &list)
	for _, it := range list.Items {
		if it.ID == "codex" {
			t.Errorf("restarted handler returned inactive codex in default GET /v1/actors")
		}
	}
}

func TestTraceUserIDPropagation(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) {
		actors := append([]model.Actor{{ID: "system", Kind: model.ActorAgent}}, loginActors...)
		e := newEnvWith(t, actors, nil)
		// Issue a seed token (CreatedBy: "system") and device tokens approved by "owner" and "boss".
		seedSecret := "agb_seed_claude_0123456789abcdef" // dummy
		if _, err := e.st.EnsureSeedToken(t.Context(), store.TokenInput{
			Actor: "claude", ClientHost: "local", Secret: seedSecret, CreatedBy: "system",
		}); err != nil {
			t.Fatal(err)
		}
		ownerApproved := e.login(t, "codex", "desk1", "owner")
		bossApproved := e.login(t, "codex", "desk2", "boss")

		h := &handler{
			opts:   Options{Token: testToken, Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))},
			actors: map[string]model.Actor{},
			store:  e.st,
		}
		for _, a := range actors {
			a.Active = true
			h.actors[a.ID] = a
		}

		var gotTrace model.Trace
		probe := h.auth(h.trace(h.bind(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotTrace = TraceFrom(r.Context())
			w.WriteHeader(http.StatusOK)
		}))))

		cases := []struct {
			name       string
			token      string
			actor      string
			wantUserID string
		}{
			{"shared token owner", testToken, "owner", "owner"},
			{"shared token boss", testToken, "boss", "boss"},
			{"device token approved by owner", ownerApproved.Secret, "codex", "owner"},
			{"device token approved by boss", bossApproved.Secret, "codex", "boss"},
			{"seed token created by system", seedSecret, "claude", "system"},
		}
		for _, tc := range cases {
			gotTrace = model.Trace{}
			req := httptest.NewRequest("GET", "/v1/probe", nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)
			req.Header.Set("X-Actor", tc.actor)
			req.Header.Set("X-Session-Id", "s-probe")
			req.Header.Set("X-Client-Host", "desk")
			rec := httptest.NewRecorder()
			probe.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: status = %d %s", tc.name, rec.Code, rec.Body.String())
			}
			if gotTrace.UserID != tc.wantUserID {
				t.Errorf("%s: Trace.UserID = %q, want %q", tc.name, gotTrace.UserID, tc.wantUserID)
			}
		}
	})

	t.Run("PostgreSQL", func(t *testing.T) {
		a := newPGActorHarness(t)
		ctx := context.Background()
		seedSecret := "agb_pg_seed_claude_0123456789abcdef" // dummy
		if _, err := a.pg.EnsureSeedToken(ctx, pgstore.CreateTokenInput{
			Actor: "claude", ClientHost: "local", Secret: seedSecret, CreatedBy: "system",
		}); err != nil {
			t.Fatal(err)
		}
		bossApproved := a.issueAgentToken(t, "codex", "desk", "boss")

		persisted, err := a.pg.ListActors(ctx)
		if err != nil {
			t.Fatal(err)
		}
		h := &handler{
			opts:    Options{Token: testToken, Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))},
			actors:  map[string]model.Actor{},
			pgStore: a.pg,
		}
		for _, act := range persisted {
			h.actors[act.ID] = act
		}

		var gotTrace model.Trace
		probe := h.auth(h.trace(h.bind(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotTrace = TraceFrom(r.Context())
			w.WriteHeader(http.StatusOK)
		}))))

		for _, tc := range []struct {
			name, token, actor, wantUserID string
		}{
			{"pg shared owner", testToken, "owner", "owner"},
			{"pg device approved by boss", bossApproved.Secret, "codex", "boss"},
			{"pg seed token", seedSecret, "claude", "system"},
		} {
			gotTrace = model.Trace{}
			req := httptest.NewRequest("GET", "/v1/probe", nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)
			req.Header.Set("X-Actor", tc.actor)
			req.Header.Set("X-Session-Id", "s-pg")
			req.Header.Set("X-Client-Host", "desk")
			rec := httptest.NewRecorder()
			probe.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: status = %d %s", tc.name, rec.Code, rec.Body.String())
			}
			if gotTrace.UserID != tc.wantUserID {
				t.Errorf("%s: Trace.UserID = %q, want %q", tc.name, gotTrace.UserID, tc.wantUserID)
			}
		}
	})
}

func TestActorRegistryConcurrentCreate(t *testing.T) {
	a := newPGActorHarness(t)
	const workers = 8
	start := make(chan struct{})
	codes := make([]int, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			req := httptest.NewRequest("POST", "/v1/actors", bytes.NewBufferString(`{"id":"racebot","kind":"agent"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+testToken)
			req.Header.Set("X-Actor", "owner")
			req.Header.Set("X-Session-Id", fmt.Sprintf("s-race-%d", idx))
			req.Header.Set("X-Client-Host", "desk")
			rec := httptest.NewRecorder()
			a.h.ServeHTTP(rec, req)
			codes[idx] = rec.Code
		}(i)
	}
	close(start)
	wg.Wait()

	created, conflicted := 0, 0
	for i, c := range codes {
		switch c {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
			conflicted++
		default:
			t.Errorf("worker %d status = %d, want 201 or 409", i, c)
		}
	}
	if created != 1 || conflicted != workers-1 {
		t.Fatalf("created=%d conflicted=%d, want 1 and %d", created, conflicted, workers-1)
	}
}

func TestActorRegistryConcurrentPatchMatchesDB(t *testing.T) {
	backends := []struct {
		name string
		make func(*testing.T) *actorTestHarness
	}{
		{"SQLite", newSQLiteActorHarness},
		{"PostgreSQL", newPGActorHarness},
	}

	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			a := b.make(t)
			ownerHdr := map[string]string{"Authorization": "Bearer " + testToken, "X-Actor": "owner"}
			if rec := a.do(t, "POST", "/v1/actors", `{"id":"togglebot","kind":"agent"}`, ownerHdr); rec.Code != http.StatusCreated {
				t.Fatalf("create togglebot: %d %s", rec.Code, rec.Body.String())
			}

			const rounds = 10
			const writers = 12
			const readers = 4

			for round := range rounds {
				start := make(chan struct{})
				writeCodes := make([]int, writers)
				readCodes := make([]int, readers)
				var wg sync.WaitGroup

				for i := range writers {
					wg.Add(1)
					go func(idx int) {
						defer wg.Done()
						<-start
						body := `{"active":false}`
						if (idx+round)%2 == 1 {
							body = `{"active":true}`
						}
						req := httptest.NewRequest("PATCH", "/v1/actors/togglebot", strings.NewReader(body))
						req.Header.Set("Content-Type", "application/json")
						req.Header.Set("Authorization", "Bearer "+testToken)
						req.Header.Set("X-Actor", "owner")
						req.Header.Set("X-Session-Id", fmt.Sprintf("s-patch-%d-%d", round, idx))
						req.Header.Set("X-Client-Host", "desk")
						rec := httptest.NewRecorder()
						a.h.ServeHTTP(rec, req)
						writeCodes[idx] = rec.Code
					}(i)
				}
				for i := range readers {
					wg.Add(1)
					go func(idx int) {
						defer wg.Done()
						<-start
						req := httptest.NewRequest("GET", "/v1/actors?include_inactive=true", nil)
						req.Header.Set("Authorization", "Bearer "+testToken)
						req.Header.Set("X-Actor", "owner")
						req.Header.Set("X-Session-Id", fmt.Sprintf("s-read-%d-%d", round, idx))
						req.Header.Set("X-Client-Host", "desk")
						rec := httptest.NewRecorder()
						a.h.ServeHTTP(rec, req)
						readCodes[idx] = rec.Code
					}(i)
				}

				close(start)
				wg.Wait()

				for i, code := range writeCodes {
					if code != http.StatusOK {
						t.Fatalf("round %d writer %d status = %d, want 200", round, i, code)
					}
				}
				for i, code := range readCodes {
					if code != http.StatusOK {
						t.Fatalf("round %d reader %d status = %d, want 200", round, i, code)
					}
				}

				var list struct {
					Items []model.Actor `json:"items"`
				}
				decodeJSON(t, a.do(t, "GET", "/v1/actors?include_inactive=true", "", ownerHdr), &list)
				var cached model.Actor
				found := false
				for _, it := range list.Items {
					if it.ID == "togglebot" {
						cached = it
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("round %d: togglebot missing from cached list", round)
				}

				if a.pg != nil {
					dbActor, err := a.pg.GetActor(context.Background(), "togglebot")
					if err != nil {
						t.Fatalf("round %d: pg.GetActor(togglebot): %v", round, err)
					}
					if cached.Active != dbActor.Active {
						t.Fatalf("round %d: cached.Active=%v != db.Active=%v", round, cached.Active, dbActor.Active)
					}
					if (cached.UpdatedAt == nil) != (dbActor.UpdatedAt == nil) ||
						(cached.UpdatedAt != nil && !cached.UpdatedAt.Time().Equal(dbActor.UpdatedAt.Time())) {
						t.Fatalf("round %d: cached.UpdatedAt=%v != db.UpdatedAt=%v", round, cached.UpdatedAt, dbActor.UpdatedAt)
					}
				}
			}
		})
	}
}

func TestTokenExchangeBlockedAfterActorDeactivation(t *testing.T) {
	backends := []struct {
		name string
		make func(*testing.T) *actorTestHarness
	}{
		{"SQLite", newSQLiteActorHarness},
		{"PostgreSQL", newPGActorHarness},
	}

	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			a := b.make(t)
			ownerHdr := map[string]string{"Authorization": "Bearer " + testToken, "X-Actor": "owner"}

			// 1. Create and approve a device authorization while claude is active.
			rec := a.do(t, "POST", "/v1/device-authorizations", `{"actor":"claude","client_host":"laptop"}`, noCredentials)
			if rec.Code != http.StatusCreated {
				t.Fatalf("create device auth = %d %s", rec.Code, rec.Body.String())
			}
			var grant model.DeviceGrant
			decodeJSON(t, rec, &grant)

			rec = a.do(t, "PATCH", "/v1/device-authorizations/"+grant.UserCode, `{"status":"approved"}`, ownerHdr)
			if rec.Code != http.StatusOK {
				t.Fatalf("approve device auth = %d %s", rec.Code, rec.Body.String())
			}

			// 2. Deactivate claude before POST /v1/tokens exchange.
			rec = a.do(t, "PATCH", "/v1/actors/claude", `{"active":false}`, ownerHdr)
			if rec.Code != http.StatusOK {
				t.Fatalf("deactivate claude = %d %s", rec.Code, rec.Body.String())
			}

			// 3. Exchange must fail with 403 forbidden (actor_inactive) and issue no token.
			eb := wantErr(t, a.do(t, "POST", "/v1/tokens", fmt.Sprintf(`{"device_code":%q}`, grant.DeviceCode), noCredentials),
				http.StatusForbidden, "forbidden", model.ReasonActorInactive)
			if eb.Error.Details[0].Field != "actor" {
				t.Errorf("inactive exchange details = %+v, want field actor", eb.Error.Details)
			}

			var tokList struct {
				Items []model.Token `json:"items"`
			}
			decodeJSON(t, a.do(t, "GET", "/v1/tokens?status=all", "", ownerHdr), &tokList)
			if len(tokList.Items) != 0 {
				t.Fatalf("tokens issued for deactivated actor = %+v, want none", tokList.Items)
			}

			// 4. The blocked device code is consumed and cannot be redeemed even after reactivation.
			if rec := a.do(t, "PATCH", "/v1/actors/claude", `{"active":true}`, ownerHdr); rec.Code != http.StatusOK {
				t.Fatalf("reactivate claude = %d %s", rec.Code, rec.Body.String())
			}
			wantErr(t, a.do(t, "POST", "/v1/tokens", fmt.Sprintf(`{"device_code":%q}`, grant.DeviceCode), noCredentials),
				http.StatusBadRequest, "expired_token", "")
		})
	}

	t.Run("UnregisteredActor", func(t *testing.T) {
		for _, isPG := range []bool{false, true} {
			name := "SQLite"
			if isPG {
				name = "PostgreSQL"
			}
			t.Run(name, func(t *testing.T) {
				h := &handler{
					opts:    Options{Token: testToken, Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)), Now: time.Now, Rand: rand.Reader},
					actors:  map[string]model.Actor{},
					devices: newDeviceStore(time.Now, rand.Reader),
				}
				d, err := h.devices.create("ghost", "desk")
				if err != nil {
					t.Fatalf("devices.create: %v", err)
				}
				if _, err := h.devices.decide(d.userCode, model.DeviceApproved, model.Trace{Actor: "owner", SessionID: "s1", ClientHost: "desk"}); err != nil {
					t.Fatalf("devices.decide: %v", err)
				}

				req := httptest.NewRequest("POST", "/v1/tokens", strings.NewReader(fmt.Sprintf(`{"device_code":%q}`, d.deviceCode)))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				if isPG {
					h.pgExchangeToken(rec, req)
				} else {
					h.exchangeToken(rec, req)
				}
				eb := wantErr(t, rec, http.StatusUnprocessableEntity, "validation_failed", model.ReasonActorNotRegistered)
				if eb.Error.Details[0].Field != "actor" {
					t.Errorf("unregistered exchange details = %+v, want field actor", eb.Error.Details)
				}
			})
		}
	})
}

func TestEventStreamDisconnectedOnActorDeactivation(t *testing.T) {
	backends := []struct {
		name string
		make func(*testing.T) *actorTestHarness
	}{
		{"SQLite", newSQLiteActorHarness},
		{"PostgreSQL", newPGActorHarness},
	}

	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			a := b.make(t)
			srv := httptest.NewServer(a.h)
			t.Cleanup(func() {
				if c, ok := a.h.(io.Closer); ok {
					_ = c.Close()
				}
				srv.Close()
			})

			ownerHdr := map[string]string{"Authorization": "Bearer " + testToken, "X-Actor": "owner"}
			if rec := a.do(t, "POST", "/v1/projects", `{"key":"AAA","name":"App A"}`, ownerHdr); rec.Code != http.StatusCreated {
				t.Fatalf("create project AAA = %d %s", rec.Code, rec.Body.String())
			}

			claudeTok := a.issueAgentToken(t, "claude", "desk", "owner")
			codexTok := a.issueAgentToken(t, "codex", "desk", "owner")

			// Open SSE streams for target actors (agent claude, user boss) and unrelated actors (agent codex, user owner).
			claudeResp, claudeCancel := openStream(t, srv.URL, "/v1/events/stream", withToken(claudeTok.Secret, "claude"))
			defer func() { claudeCancel(); claudeResp.Body.Close() }()
			if claudeResp.StatusCode != http.StatusOK {
				t.Fatalf("claude stream status = %d", claudeResp.StatusCode)
			}

			bossResp, bossCancel := openStream(t, srv.URL, "/v1/events/stream", map[string]string{"X-Actor": "boss"})
			defer func() { bossCancel(); bossResp.Body.Close() }()
			if bossResp.StatusCode != http.StatusOK {
				t.Fatalf("boss stream status = %d", bossResp.StatusCode)
			}

			codexResp, codexCancel := openStream(t, srv.URL, "/v1/events/stream?project=AAA&kind=message.created", withToken(codexTok.Secret, "codex"))
			defer func() { codexCancel(); codexResp.Body.Close() }()
			if codexResp.StatusCode != http.StatusOK {
				t.Fatalf("codex stream status = %d", codexResp.StatusCode)
			}
			codexRd := bufio.NewReader(codexResp.Body)

			ownerResp, ownerCancel := openStream(t, srv.URL, "/v1/events/stream?project=AAA&kind=message.created", map[string]string{"X-Actor": "owner"})
			defer func() { ownerCancel(); ownerResp.Body.Close() }()
			if ownerResp.StatusCode != http.StatusOK {
				t.Fatalf("owner stream status = %d", ownerResp.StatusCode)
			}
			ownerRd := bufio.NewReader(ownerResp.Body)

			// Deactivating claude disconnects claude's open SSE stream immediately.
			if rec := a.do(t, "PATCH", "/v1/actors/claude", `{"active":false}`, ownerHdr); rec.Code != http.StatusOK {
				t.Fatalf("deactivate claude = %d %s", rec.Code, rec.Body.String())
			}
			waitStreamEOF(t, claudeResp.Body, 2*time.Second)

			// Deactivating user actor boss disconnects boss's open shared-token SSE stream immediately.
			if rec := a.do(t, "PATCH", "/v1/actors/boss", `{"active":false}`, ownerHdr); rec.Code != http.StatusOK {
				t.Fatalf("deactivate boss = %d %s", rec.Code, rec.Body.String())
			}
			waitStreamEOF(t, bossResp.Body, 2*time.Second)

			// Subsequent SSE open by deactivated actor is rejected with 403 actor_inactive.
			wantErr(t, a.do(t, "GET", "/v1/events/stream", "", withToken(claudeTok.Secret, "claude")),
				http.StatusForbidden, "forbidden", model.ReasonActorInactive)

			// Unrelated streams (codex, owner) remain connected and receive live events.
			if rec := a.do(t, "POST", "/v1/projects/AAA/messages", `{"title":"alive","body":"still connected"}`, ownerHdr); rec.Code != http.StatusCreated {
				t.Fatalf("create message = %d %s", rec.Code, rec.Body.String())
			}
			for name, rd := range map[string]*bufio.Reader{
				"codex": codexRd,
				"owner": ownerRd,
			} {
				f := readSSEEvent(t, rd, 2*time.Second)
				if f.Event != "message.created" {
					t.Errorf("%s stream got event %q, want message.created", name, f.Event)
				}
			}
		})
	}
}
