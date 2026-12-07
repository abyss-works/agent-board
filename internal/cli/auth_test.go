package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const (
	authLinkLoginRespJSON  = `{"id":11,"actor":"owner","kind":"login","code":"agbl_testsecret01","path":"/?login=agbl_testsecret01","expires_at":"2026-10-17T06:01:00.000Z","created_by":"owner"}`
	authLinkInviteRespJSON = `{"id":12,"actor":"alice","kind":"invite","code":"agbl_testsecret02","path":"/?login=agbl_testsecret02","expires_at":"2026-10-17T06:46:00.000Z","created_by":"owner"}`
	userOnlyErrJSON        = `{"error":{"code":"forbidden","message":"사용자 행위자만 호출할 수 있습니다.","details":[{"reason":"user_only","message":"행위자 토큰으로는 호출할 수 없는 경로입니다."}]}}`
)

func TestAuthLinkNormalAndJSONOutput(t *testing.T) {
	srv := newFakeServer(t)
	srv.on("POST", "/v1/auth/links", canned{status: 201, body: authLinkLoginRespJSON})

	// TTY output: defaults empty actor to "owner" when token exists,
	// prints only URL on stdout and KST expiry guidance on stderr.
	h := newHarness(t, srv, true)
	delete(h.env, "AGB_ACTOR")
	h.env["AGB_URL"] += "/"

	if code := h.run("auth", "link"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, h.stderr)
	}
	wantURL := srv.srv.URL + "/?login=agbl_testsecret01"
	if got := h.stdout.String(); got != wantURL+"\n" {
		t.Errorf("stdout = %q, want %q", got, wantURL+"\n")
	}
	wantStderr := "대상 사용자: owner (1회용, 만료: 2026-10-17 15:01)\n"
	if got := h.stderr.String(); got != wantStderr {
		t.Errorf("stderr = %q, want %q", got, wantStderr)
	}
	req := srv.last()
	if req.Header.Get("X-Actor") != "owner" {
		t.Errorf("X-Actor = %q, want owner", req.Header.Get("X-Actor"))
	}
	if strings.TrimSpace(req.Body) != "{}" {
		t.Errorf("body = %s, want {}", req.Body)
	}

	// JSON output with --for and --ttl.
	srv.on("POST", "/v1/auth/links", canned{status: 201, body: authLinkInviteRespJSON})
	hj := newHarness(t, srv, false)
	hj.env["AGB_ACTOR"] = "owner"
	if code := hj.run("auth", "link", "--for", "alice", "--ttl", "1h"); code != 0 {
		t.Fatalf("json code=%d stderr=%s", code, hj.stderr)
	}
	if hj.stderr.Len() != 0 {
		t.Errorf("json mode stderr = %q, want empty", hj.stderr.String())
	}
	var gotBody map[string]any
	if err := json.Unmarshal([]byte(srv.last().Body), &gotBody); err != nil {
		t.Fatalf("request body: %v", err)
	}
	if gotBody["actor"] != "alice" || gotBody["ttl_seconds"] != float64(3600) {
		t.Errorf("request body = %+v, want actor=alice ttl_seconds=3600", gotBody)
	}
	var out map[string]any
	if err := json.Unmarshal(hj.stdout.Bytes(), &out); err != nil {
		t.Fatalf("stdout json: %v (%s)", err, hj.stdout.String())
	}
	if out["id"] != float64(12) || out["actor"] != "alice" || out["kind"] != "invite" ||
		out["url"] != srv.srv.URL+"/?login=agbl_testsecret02" ||
		out["expires_at"] != "2026-10-17T06:46:00.000Z" || out["created_by"] != "owner" {
		t.Errorf("json output = %+v", out)
	}
	if _, hasCode := out["code"]; hasCode {
		t.Errorf("json output should not expose separate code field: %+v", out)
	}

	// Boundary TTL values: 1m and 24h are accepted.
	for _, tc := range []struct {
		ttl  string
		want float64
	}{
		{"1m", 60},
		{"24h", 86400},
	} {
		if code := hj.run("auth", "link", "--ttl", tc.ttl); code != 0 {
			t.Fatalf("--ttl %s: code=%d stderr=%s", tc.ttl, code, hj.stderr)
		}
		var b map[string]any
		if err := json.Unmarshal([]byte(srv.last().Body), &b); err != nil {
			t.Fatal(err)
		}
		if b["ttl_seconds"] != tc.want {
			t.Errorf("--ttl %s: ttl_seconds=%v, want %v", tc.ttl, b["ttl_seconds"], tc.want)
		}
	}
}

func TestAuthLinkUsageErrors(t *testing.T) {
	srv := newFakeServer(t)
	h := newHarness(t, srv, true)
	h.env["AGB_ACTOR"] = "owner"

	for _, args := range [][]string{
		{"auth"},
		{"auth", "link", "extra"},
		{"auth", "link", "--ttl", ""},
		{"auth", "link", "--ttl", "notaduration"},
		{"auth", "link", "--ttl", "59s"},
		{"auth", "link", "--ttl", "24h1s"},
		{"auth", "link", "--for", ""},
		{"auth", "link", "--for", "Bad_User"},
	} {
		if code := h.run(args...); code != 2 {
			t.Errorf("%v: code=%d, want 2 (stderr=%s)", args, code, h.stderr)
		}
	}
	if len(srv.reqs) != 0 {
		t.Errorf("usage errors sent %d requests", len(srv.reqs))
	}

	// Missing token -> exit 2.
	delete(h.env, "AGB_TOKEN")
	if code := h.run("auth", "link"); code != 2 {
		t.Errorf("no token: code=%d, want 2 (stderr=%s)", code, h.stderr)
	}

	// Missing URL -> exit 2.
	h.env["AGB_TOKEN"] = "test-token-0123456789abcdef0123456789"
	delete(h.env, "AGB_URL")
	if code := h.run("auth", "link"); code != 2 {
		t.Errorf("no url: code=%d, want 2 (stderr=%s)", code, h.stderr)
	}
}

func TestWebLocalModeSkipsAuthLink(t *testing.T) {
	srv := newFakeServer(t)
	srv.on("GET", "/v1/auth/session", canned{status: 200, body: `{"authenticated":false,"local_mode":true,"needs_setup":false,"passkey_available":false}`})

	h := newHarness(t, srv, false)
	var opened []string
	h.app.OpenBrowser = func(u string) error {
		opened = append(opened, u)
		return nil
	}

	if code := h.run("web"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, h.stderr)
	}
	wantURL := srv.srv.URL + "/"
	if len(opened) != 1 || opened[0] != wantURL {
		t.Errorf("opened = %v, want [%s]", opened, wantURL)
	}
	if len(srv.reqs) != 1 || srv.reqs[0].Method != "GET" || srv.reqs[0].Path != "/v1/auth/session" {
		t.Fatalf("requests = %+v", srv.reqs)
	}
	for _, hdr := range []string{"Authorization", "X-Actor", "X-Session-Id", "X-Client-Host"} {
		if srv.reqs[0].Header.Get(hdr) != "" {
			t.Errorf("GET /v1/auth/session unexpectedly sent %s", hdr)
		}
	}
	var out struct {
		URL               string `json:"url"`
		AuthenticatedLink bool   `json:"authenticated_link"`
		Opened            bool   `json:"opened"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil {
		t.Fatalf("stdout json: %v (%s)", err, h.stdout.String())
	}
	if out.URL != wantURL || out.AuthenticatedLink || !out.Opened {
		t.Errorf("json output = %+v", out)
	}

	// With --no-browser in TTY mode.
	opened = nil
	ht := newHarness(t, srv, true)
	ht.app.OpenBrowser = func(u string) error {
		opened = append(opened, u)
		return nil
	}
	if code := ht.run("web", "--no-browser"); code != 0 {
		t.Fatalf("no-browser code=%d stderr=%s", code, ht.stderr)
	}
	if len(opened) != 0 {
		t.Errorf("--no-browser opened %v", opened)
	}
	if got := ht.stdout.String(); got != wantURL+"\n" {
		t.Errorf("stdout = %q, want %q", got, wantURL+"\n")
	}
}

func TestWebRemoteIssuesOneTimeLink(t *testing.T) {
	srv := newFakeServer(t)
	srv.on("GET", "/v1/auth/session", canned{status: 200, body: `{"authenticated":false,"local_mode":false,"needs_setup":false,"passkey_available":true}`})
	srv.on("POST", "/v1/auth/links", canned{status: 201, body: authLinkInviteRespJSON})

	h := newHarness(t, srv, false)
	delete(h.env, "AGB_ACTOR")
	var opened []string
	h.app.OpenBrowser = func(u string) error {
		opened = append(opened, u)
		return nil
	}

	if code := h.run("web", "--for", "alice"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, h.stderr)
	}
	wantURL := srv.srv.URL + "/?login=agbl_testsecret02"
	if len(opened) != 1 || opened[0] != wantURL {
		t.Errorf("opened = %v, want [%s]", opened, wantURL)
	}
	linkReq := srv.lastMatching("POST", "/v1/auth/links")
	if linkReq.Header.Get("X-Actor") != "owner" {
		t.Errorf("X-Actor = %q, want owner", linkReq.Header.Get("X-Actor"))
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(linkReq.Body), &body); err != nil {
		t.Fatal(err)
	}
	if body["actor"] != "alice" {
		t.Errorf("body = %+v, want actor=alice", body)
	}
	var out struct {
		URL               string `json:"url"`
		AuthenticatedLink bool   `json:"authenticated_link"`
		Opened            bool   `json:"opened"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil {
		t.Fatalf("stdout json: %v", err)
	}
	if out.URL != wantURL || !out.AuthenticatedLink || !out.Opened {
		t.Errorf("json output = %+v", out)
	}
}

func TestWebRemoteFallbacksAndErrors(t *testing.T) {
	srv := newFakeServer(t)
	srv.on("GET", "/v1/auth/session", canned{status: 200, body: `{"authenticated":false,"local_mode":false,"needs_setup":false,"passkey_available":true}`})
	srv.on("POST", "/v1/auth/links", canned{status: 403, body: userOnlyErrJSON})

	// Agent token (403 user_only) falls back to root passkey page.
	h := newHarness(t, srv, false)
	var opened []string
	h.app.OpenBrowser = func(u string) error {
		opened = append(opened, u)
		return nil
	}
	if code := h.run("web"); code != 0 {
		t.Fatalf("agent fallback code=%d stderr=%s", code, h.stderr)
	}
	wantRoot := srv.srv.URL + "/"
	if len(opened) != 1 || opened[0] != wantRoot {
		t.Errorf("opened = %v, want [%s]", opened, wantRoot)
	}
	var out struct {
		URL               string `json:"url"`
		AuthenticatedLink bool   `json:"authenticated_link"`
		Opened            bool   `json:"opened"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil {
		t.Fatalf("stdout json: %v", err)
	}
	if out.URL != wantRoot || out.AuthenticatedLink || !out.Opened {
		t.Errorf("agent fallback json = %+v", out)
	}

	// No token skips POST /v1/auth/links and opens root page.
	before := len(srv.reqs)
	delete(h.env, "AGB_TOKEN")
	opened = nil
	if code := h.run("web", "--no-browser"); code != 0 {
		t.Fatalf("no-token code=%d stderr=%s", code, h.stderr)
	}
	for _, r := range srv.reqs[before:] {
		if r.Path == "/v1/auth/links" {
			t.Errorf("no-token should not call POST /v1/auth/links")
		}
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil {
		t.Fatalf("stdout json: %v", err)
	}
	if out.URL != wantRoot || out.AuthenticatedLink || out.Opened {
		t.Errorf("no-token json = %+v", out)
	}

	// OpenBrowser error reports on stderr, sets opened=false, exits 0.
	h.app.OpenBrowser = func(string) error { return errors.New("no display") }
	if code := h.run("web"); code != 0 {
		t.Fatalf("browser fail code=%d stderr=%s", code, h.stderr)
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil {
		t.Fatalf("stdout json: %v", err)
	}
	if out.Opened {
		t.Errorf("expected opened=false when OpenBrowser fails")
	}

	// Unexpected API error (e.g. 500) is not swallowed.
	h.env["AGB_TOKEN"] = "test-token-0123456789abcdef0123456789"
	srv.on("POST", "/v1/auth/links", canned{status: 500, body: `{"error":{"code":"internal","message":"서버 오류입니다."}}`})
	if code := h.run("web", "--no-browser"); code != 1 {
		t.Errorf("500 error: code=%d, want 1", code)
	}
}

func TestWebUsageErrorsAndHelp(t *testing.T) {
	h := newHarness(t, nil, true)
	for _, args := range [][]string{
		{"web"},
		{"web", "extra"},
		{"web", "--for", ""},
		{"web", "--for", "Bad_User"},
	} {
		if code := h.run(args...); code != 2 {
			t.Errorf("%v: code=%d, want 2 (stderr=%s)", args, code, h.stderr)
		}
	}
	for _, args := range [][]string{
		{"auth", "--help"},
		{"auth", "link", "--help"},
		{"web", "--help"},
	} {
		if code := h.run(args...); code != 0 {
			t.Errorf("%v: code=%d stderr=%s", args, code, h.stderr)
		}
	}
	for _, cmd := range []string{"auth", "web"} {
		if !strings.Contains(Usage, "\n  "+cmd+" ") {
			t.Errorf("Usage does not list %q", cmd)
		}
	}
}
