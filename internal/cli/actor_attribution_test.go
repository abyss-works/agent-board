package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestActorCommands(t *testing.T) {
	srv := newFakeServer(t)
	srv.on("GET", "/v1/actors", canned{body: `{"items":[` +
		`{"id":"owner","kind":"user","active":true},` +
		`{"id":"claude","kind":"agent","active":true,"updated_at":"2026-12-03T10:00:00.000Z","updated_by":"owner"},` +
		`{"id":"retired","kind":"agent","active":false,"updated_at":"2026-12-03T11:00:00.000Z","updated_by":"owner"}` +
		`]}`})
	srv.on("POST", "/v1/actors", canned{status: 201, body: `{"id":"helper","kind":"agent","active":true,"updated_at":"2026-12-03T12:00:00.000Z","updated_by":"owner"}`})
	srv.on("PATCH", "/v1/actors/helper", canned{body: `{"id":"helper","kind":"agent","active":false,"updated_at":"2026-12-03T12:05:00.000Z","updated_by":"owner"}`})
	h := newHarness(t, srv, true)
	h.app.TermWidth = 0

	// agb actor list
	if code := h.run("actor", "list"); code != 0 {
		t.Fatalf("actor list: code=%d stderr=%s", code, h.stderr)
	}
	if req := srv.last(); req.Method != "GET" || req.Path != "/v1/actors" || req.Query.Encode() != "" {
		t.Errorf("actor list req = %s %s?%s", req.Method, req.Path, req.Query.Encode())
	}
	for _, want := range []string{"ID", "KIND", "ACTIVE", "owner", "claude", "true"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("actor list output lacks %q:\n%s", want, h.stdout.String())
		}
	}

	// agb actor list --include-inactive
	if code := h.run("actor", "list", "--include-inactive"); code != 0 {
		t.Fatalf("actor list --include-inactive: code=%d stderr=%s", code, h.stderr)
	}
	if req := srv.last(); req.Query.Get("include_inactive") != "true" {
		t.Errorf("query = %v", req.Query)
	}
	if !strings.Contains(h.stdout.String(), "retired") || !strings.Contains(h.stdout.String(), "false") {
		t.Errorf("inactive actor missing:\n%s", h.stdout.String())
	}

	// agb actor list --json
	if code := h.run("actor", "list", "--json"); code != 0 {
		t.Fatalf("actor list --json: code=%d stderr=%s", code, h.stderr)
	}
	var parsed struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &parsed); err != nil || len(parsed.Items) != 3 {
		t.Errorf("json output = %q, err=%v", h.stdout.String(), err)
	}

	// agb actors --include-inactive
	if code := h.run("actors", "--include-inactive"); code != 0 {
		t.Fatalf("actors --include-inactive: code=%d stderr=%s", code, h.stderr)
	}
	if req := srv.last(); req.Path != "/v1/actors" || req.Query.Get("include_inactive") != "true" {
		t.Errorf("actors req = %s?%s", req.Path, req.Query.Encode())
	}

	// agb actor create
	if code := h.run("actor", "create", "helper", "--kind", "agent"); code != 0 {
		t.Fatalf("actor create: code=%d stderr=%s", code, h.stderr)
	}
	req := srv.last()
	if req.Method != "POST" || req.Path != "/v1/actors" {
		t.Errorf("actor create req = %s %s", req.Method, req.Path)
	}
	body := decodeBody(t, req)
	if body["id"] != "helper" || body["kind"] != "agent" {
		t.Errorf("actor create body = %v", body)
	}
	for _, want := range []string{"helper", "agent", "true"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("actor create output lacks %q:\n%s", want, h.stdout.String())
		}
	}

	// agb actor disable
	if code := h.run("actor", "disable", "helper"); code != 0 {
		t.Fatalf("actor disable: code=%d stderr=%s", code, h.stderr)
	}
	req = srv.last()
	if req.Method != "PATCH" || req.Path != "/v1/actors/helper" || decodeBody(t, req)["active"] != false {
		t.Errorf("actor disable req = %s %s body=%s", req.Method, req.Path, req.Body)
	}

	// agb actor enable
	srv.on("PATCH", "/v1/actors/helper", canned{body: `{"id":"helper","kind":"agent","active":true}`})
	if code := h.run("actor", "enable", "helper"); code != 0 {
		t.Fatalf("actor enable: code=%d stderr=%s", code, h.stderr)
	}
	req = srv.last()
	if req.Method != "PATCH" || req.Path != "/v1/actors/helper" || decodeBody(t, req)["active"] != true {
		t.Errorf("actor enable req = %s %s body=%s", req.Method, req.Path, req.Body)
	}

	// Usage errors
	for _, args := range [][]string{
		{"actor", "create"},
		{"actor", "create", "helper"},
		{"actor", "enable"},
		{"actor", "disable"},
		{"actor", "list", "extra"},
	} {
		if code := h.run(args...); code != 2 {
			t.Errorf("%v: code=%d, want 2 (stderr=%s)", args, code, h.stderr)
		}
	}
}

func TestActorRegistryErrorHints(t *testing.T) {
	const (
		notRegistered = `{"error":{"code":"validation_failed","message":"요청 값이 규칙에 맞지 않습니다.","details":[{"field":"actor","reason":"actor_not_registered","message":"사전 등록되지 않은 행위자입니다."}]}}`
		inactive      = `{"error":{"code":"forbidden","message":"비활성화된 행위자입니다.","details":[{"field":"actor","reason":"actor_inactive","message":"비활성 상태인 행위자는 요청할 수 없습니다."}]}}`
	)
	srv := newFakeServer(t)
	h := newHarness(t, srv, true)

	srv.on("GET", "/v1/actors/me", canned{status: 422, body: notRegistered})
	if code := h.run("--actor", "newbot", "whoami"); code != 1 {
		t.Fatalf("422 actor_not_registered: code=%d", code)
	}
	for _, want := range []string{"422 validation_failed", "actor_not_registered", "agb actor create newbot --kind agent"} {
		if !strings.Contains(h.stderr.String(), want) {
			t.Errorf("422 stderr lacks %q:\n%s", want, h.stderr.String())
		}
	}

	srv.on("GET", "/v1/actors/me", canned{status: 403, body: inactive})
	if code := h.run("--actor", "oldbot", "whoami"); code != 1 {
		t.Fatalf("403 actor_inactive: code=%d", code)
	}
	for _, want := range []string{"403 forbidden", "actor_inactive", "agb actor enable oldbot"} {
		if !strings.Contains(h.stderr.String(), want) {
			t.Errorf("403 stderr lacks %q:\n%s", want, h.stderr.String())
		}
	}

	// JSON mode preserves raw server error body
	hj := newHarness(t, srv, false)
	if code := hj.run("--actor", "oldbot", "whoami"); code != 1 || hj.stderr.String() != inactive+"\n" {
		t.Errorf("json 403: code=%d stderr=%q", code, hj.stderr.String())
	}
}

func TestIssueAndDoingSessionSummaryRendering(t *testing.T) {
	issueWithSessions := `{
		"key":"DEMO-7","project":"DEMO","number":7,"title":"세션 귀속 노출","body":"본문",
		"type":"feature","status":"doing","priority":"P1","labels":[],"parent":null,"depends_on":[],"refs":[],
		"recheck_condition":null,"decision_needed":null,"topic":null,"topic_path":null,"milestone":null,"milestone_name":null,
		"status_reason":null,"verification_state":"none","verification_note":null,"verified_at":null,"verified_by":null,
		"version":2,"created_at":"2026-12-03T01:00:00.000Z","updated_at":"2026-12-03T02:00:00.000Z","closed_at":null,
		"status_changed_at":"2026-12-03T01:30:00.000Z","status_changed_by":"codex","created_by":"claude","updated_by":"codex",
		"created_session":{"id":1,"actor":"claude","session_id":"sess-create","host":"devbox","user_id":"owner","stale":false},
		"updated_session":{"id":2,"actor":"codex","session_id":"sess-update","host":"buildbox","user_id":"owner","stale":false},
		"claimed_session":{"id":3,"actor":"codex","session_id":"sess-claim","host":"buildbox","user_id":"owner","stale":true},
		"last_worked_session":{"id":4,"actor":"codex","session_id":"sess-work","host":"buildbox","user_id":"owner","stale":false},
		"completed_session":{"id":5,"actor":"gemini","session_id":"sess-done","host":"runner","user_id":"owner","stale":false}
	}`
	overviewWithSessions := `{
		"project":{"key":"DEMO","name":"데모","status":"active","created_at":"2026-12-01T00:00:00.000Z","updated_at":"2026-12-01T00:00:00.000Z","created_by":"owner","updated_by":"owner",
			"created_session":{"id":10,"actor":"owner","session_id":"sess-proj","host":"desk","user_id":"owner","stale":false}},
		"generated_at":"2026-12-03T03:00:00.000Z",
		"counts":{"total":1,"open":1,"by_status":{"backlog":0,"doing":1,"review":0,"done":0,"cancelled":0,"deleted":0},"by_type":{"feature":1,"bug":0,"design":0,"idea":0,"observation":0},"by_priority":{"P0":0,"P1":1,"P2":0,"P3":0}},
		"doing":{"total":1,"items":[{
			"key":"DEMO-7","project":"DEMO","number":7,"title":"세션 귀속 노출","type":"feature","status":"doing","priority":"P1",
			"labels":[],"parent":null,"depends_on":[],"refs":[],"recheck_condition":null,"version":2,
			"created_at":"2026-12-03T01:00:00.000Z","updated_at":"2026-12-03T02:00:00.000Z","closed_at":null,
			"status_changed_at":"2026-12-03T01:30:00.000Z","status_changed_by":"codex","created_by":"claude","updated_by":"codex",
			"claimed_session":{"id":3,"actor":"codex","session_id":"sess-claim","host":"buildbox","user_id":"owner","stale":true},
			"last_worked_session":{"id":4,"actor":"codex","session_id":"sess-work","host":"buildbox","user_id":"owner","stale":false},
			"holder":{"actor":"codex","session_id":"sess-claim","last_active_at":"2026-12-03T01:40:00.000Z","stale":true,"source":"claim"}
		}]},
		"review":{"total":0,"items":[]},"blocked":{"total":0,"items":[]},"decisions":{"total":0,"items":[]},
		"next":{"total":0,"items":[]},"unverified":{"total":0,"items":[]},"recent_activity":{"total":0,"items":[]}
	}`

	srv := newFakeServer(t)
	srv.on("GET", "/v1/issues/DEMO-7", canned{body: issueWithSessions})
	srv.on("GET", "/v1/issues/DEMO-7/activity", canned{body: `{"items":[],"total":0,"limit":50,"offset":0}`})
	srv.on("GET", "/v1/issues/DEMO-7/claims", canned{body: `{"items":[],"total":0,"limit":50,"offset":0}`})
	srv.on("GET", "/v1/projects/DEMO/overview", canned{body: overviewWithSessions})
	h := newHarness(t, srv, true)
	h.app.TermWidth = 0

	// issue show (alias of issue get)
	if code := h.run("issue", "show", "DEMO-7"); code != 0 {
		t.Fatalf("issue show: code=%d stderr=%s", code, h.stderr)
	}
	out := h.stdout.String()
	for _, want := range []string{
		"created_session:", "claude/sess-create (devbox, user:owner)",
		"updated_session:", "codex/sess-update (buildbox, user:owner)",
		"claimed_session:", "codex/sess-claim (buildbox, user:owner, stale)",
		"last_worked_session:", "codex/sess-work (buildbox, user:owner)",
		"completed_session:", "gemini/sess-done (runner, user:owner)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("issue show lacks %q:\n%s", want, out)
		}
	}

	// doing table in overview
	if code := h.run("project", "overview", "DEMO"); code != 0 {
		t.Fatalf("overview: code=%d stderr=%s", code, h.stderr)
	}
	ovOut := h.stdout.String()
	for _, want := range []string{
		"owner/sess-proj (desk, user:owner)",
		"HOLDER", "LAST_WORKED",
		"codex/sess-claim (buildbox, user:owner, stale)",
		"codex/sess-work (buildbox, user:owner)",
	} {
		if !strings.Contains(ovOut, want) {
			t.Errorf("overview lacks %q:\n%s", want, ovOut)
		}
	}
}

func TestRecordListSessionFilterAndSpecSessionRendering(t *testing.T) {
	recordsListJSON := `{"items":[{
		"id":1,"project":"DEMO","name":"2026-12-03-1000-decision-auth.md","kind":"decision","title":"인증 결정",
		"tags":["auth"],"archived":false,"imported":false,"sha256":"abc","size_bytes":120,
		"created_at":"2026-12-03T01:00:00.000Z","created_by":"claude","updated_at":"2026-12-03T01:00:00.000Z","updated_by":"claude",
		"created_session":{"id":1,"actor":"claude","session_id":"sess-rec","host":"devbox","user_id":"owner","stale":false},
		"updated_session":{"id":1,"actor":"claude","session_id":"sess-rec","host":"devbox","user_id":"owner","stale":false}
	}],"total":1,"limit":50,"offset":0}`
	recordDetailJSON := `{
		"id":1,"project":"DEMO","name":"2026-12-03-1000-decision-auth.md","kind":"decision","title":"인증 결정",
		"tags":["auth"],"archived":false,"imported":false,"sha256":"abc","size_bytes":120,"content":"# 인증 결정\n본문",
		"created_at":"2026-12-03T01:00:00.000Z","created_by":"claude","updated_at":"2026-12-03T01:00:00.000Z","updated_by":"claude",
		"created_session":{"id":1,"actor":"claude","session_id":"sess-rec","host":"devbox","user_id":"owner","stale":false},
		"updated_session":{"id":2,"actor":"codex","session_id":"sess-upd","host":"buildbox","user_id":"owner","stale":true}
	}`
	specsListJSON := `{"items":[{
		"id":2,"project":"DEMO","slug":"api-contract","kind":"spec","title":"API 계약","tags":["api"],
		"current_revision_no":3,"sha256":"def","size_bytes":240,"archived":false,
		"created_at":"2026-12-01T00:00:00.000Z","created_by":"claude","updated_at":"2026-12-03T02:00:00.000Z","updated_by":"codex",
		"created_session":{"id":1,"actor":"claude","session_id":"sess-spec-c","host":"devbox","user_id":"owner","stale":false},
		"updated_session":{"id":2,"actor":"codex","session_id":"sess-spec-u","host":"buildbox","user_id":"owner","stale":false}
	}],"total":1,"limit":50,"offset":0}`
	specDetailJSON := `{
		"id":2,"project":"DEMO","slug":"api-contract","kind":"spec","title":"API 계약","tags":["api"],
		"current_revision_no":3,"sha256":"def","size_bytes":240,"archived":false,"content":"# API 계약\n세부 내용",
		"created_at":"2026-12-01T00:00:00.000Z","created_by":"claude","updated_at":"2026-12-03T02:00:00.000Z","updated_by":"codex",
		"created_session":{"id":1,"actor":"claude","session_id":"sess-spec-c","host":"devbox","user_id":"owner","stale":false},
		"updated_session":{"id":2,"actor":"codex","session_id":"sess-spec-u","host":"buildbox","user_id":"owner","stale":false}
	}`

	srv := newFakeServer(t)
	srv.on("GET", "/v1/projects/DEMO/records", canned{body: recordsListJSON})
	srv.on("GET", "/v1/projects/DEMO/records/2026-12-03-1000-decision-auth.md", canned{body: recordDetailJSON})
	srv.on("GET", "/v1/projects/DEMO/specs", canned{body: specsListJSON})
	srv.on("GET", "/v1/projects/DEMO/specs/api-contract", canned{body: specDetailJSON})
	h := newHarness(t, srv, true)
	h.app.TermWidth = 0

	// agb record list with --session
	if code := h.run("record", "list", "DEMO", "--session", "claude/sess-rec", "--kind", "decision", "--include-archived"); code != 0 {
		t.Fatalf("record list: code=%d stderr=%s", code, h.stderr)
	}
	req := srv.last()
	if req.Path != "/v1/projects/DEMO/records" || req.Query.Get("session") != "claude/sess-rec" || req.Query.Get("kind") != "decision" || req.Query.Get("include_archived") != "true" {
		t.Errorf("record list req = %s?%s", req.Path, req.Query.Encode())
	}
	for _, want := range []string{"2026-12-03-1000-decision-auth.md", "인증 결정", "claude/sess-rec (devbox, user:owner)"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("record list lacks %q:\n%s", want, h.stdout.String())
		}
	}

	// agb record list -p DEMO --session sess-rec
	if code := h.run("record", "list", "-p", "DEMO", "--session", "sess-rec"); code != 0 {
		t.Fatalf("record list -p: code=%d stderr=%s", code, h.stderr)
	}
	if req := srv.last(); req.Path != "/v1/projects/DEMO/records" || req.Query.Get("session") != "sess-rec" {
		t.Errorf("record list -p req = %s?%s", req.Path, req.Query.Encode())
	}

	// agb doc list -p DEMO --session claude/sess-rec routes to /v1/projects/DEMO/records?session=...
	if code := h.run("doc", "list", "-p", "DEMO", "--session", "claude/sess-rec"); code != 0 {
		t.Fatalf("doc list --session: code=%d stderr=%s", code, h.stderr)
	}
	if req := srv.last(); req.Path != "/v1/projects/DEMO/records" || req.Query.Get("session") != "claude/sess-rec" {
		t.Errorf("doc list --session req = %s?%s", req.Path, req.Query.Encode())
	}
	if !strings.Contains(h.stdout.String(), "claude/sess-rec (devbox, user:owner)") {
		t.Errorf("doc list --session lacks session summary:\n%s", h.stdout.String())
	}

	// agb doc list --session without -p returns usage error
	if code := h.run("doc", "list", "--session", "sess-rec"); code != 2 {
		t.Errorf("doc list --session without project: code=%d, want 2", code)
	}

	// agb record get
	if code := h.run("record", "get", "DEMO", "2026-12-03-1000-decision-auth.md"); code != 0 {
		t.Fatalf("record get: code=%d stderr=%s", code, h.stderr)
	}
	for _, want := range []string{"created_session:", "claude/sess-rec (devbox, user:owner)", "updated_session:", "codex/sess-upd (buildbox, user:owner, stale)", "# 인증 결정"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("record get lacks %q:\n%s", want, h.stdout.String())
		}
	}

	// agb spec list
	if code := h.run("spec", "list", "DEMO"); code != 0 {
		t.Fatalf("spec list: code=%d stderr=%s", code, h.stderr)
	}
	for _, want := range []string{"api-contract", "API 계약", "claude/sess-spec-c (devbox, user:owner)", "codex/sess-spec-u (buildbox, user:owner)"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("spec list lacks %q:\n%s", want, h.stdout.String())
		}
	}

	// agb spec get
	if code := h.run("spec", "get", "DEMO", "api-contract"); code != 0 {
		t.Fatalf("spec get: code=%d stderr=%s", code, h.stderr)
	}
	for _, want := range []string{"created_session:", "claude/sess-spec-c (devbox, user:owner)", "updated_session:", "codex/sess-spec-u (buildbox, user:owner)", "# API 계약"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("spec get lacks %q:\n%s", want, h.stdout.String())
		}
	}
}

func TestSessionListAndGetExposeUserID(t *testing.T) {
	sessJSON := `{"id":11,"actor":"claude","session_id":"sess-u1","user_id":"owner","named":true,"first_seen_at":"2026-12-03T00:00:00.000Z","last_seen_at":"2026-12-03T01:00:00.000Z","last_host":"devbox","last_project":"DEMO","parent":null,"role":"main","issue":"DEMO-1","location":null,"location_conflicts":[],"stale":false,"updated_at":"2026-12-03T01:00:00.000Z","children":[]}`
	srv := newFakeServer(t)
	srv.on("GET", "/v1/sessions", canned{body: `{"items":[` + sessJSON + `],"total":1,"limit":50,"offset":0}`})
	srv.on("GET", "/v1/sessions/claude/sess-u1", canned{body: sessJSON})
	h := newHarness(t, srv, true)
	h.app.TermWidth = 0

	if code := h.run("session", "list"); code != 0 {
		t.Fatalf("session list: code=%d stderr=%s", code, h.stderr)
	}
	for _, want := range []string{"USER", "owner", "sess-u1"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("session list lacks %q:\n%s", want, h.stdout.String())
		}
	}

	if code := h.run("session", "get", "claude/sess-u1"); code != 0 {
		t.Fatalf("session get: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "user_id:") || !strings.Contains(h.stdout.String(), "owner") {
		t.Errorf("session get lacks user_id:\n%s", h.stdout.String())
	}
}
