package cli

import "testing"

func TestPersonalScopeExplicitCLIEnforcement(t *testing.T) {
	srv := newFakeServer(t)
	srv.on("POST", "/v1/context/query", canned{body: `{"items":[]}`})
	srv.on("POST", "/v1/projects/personal/records", canned{body: `{"id":1,"project":"U123456789","name":"note.md"}`})
	srv.on("PUT", "/v1/projects/personal/specs/my-spec", canned{body: `{"id":1,"project":"U123456789","slug":"my-spec"}`})
	h := newHarness(t, srv, true)

	// 1. Omitted <PROJECT> must fail with exit code 2 (no silent fallback to personal).
	for _, args := range [][]string{
		{"record", "add", "note.md", "--kind", "note", "--body", "hi"},
		{"record", "list"},
		{"spec", "put", "my-spec", "--body", "hi"},
		{"spec", "list"},
	} {
		if code := h.run(args...); code != 2 {
			t.Errorf("%v: code=%d want 2 (stderr=%s)", args, code, h.stderr.String())
		}
	}

	// 2. personal or --include-personal without --user must fail with exit code 2.
	for _, args := range [][]string{
		{"context", "hello", "-p", "personal"},
		{"context", "hello", "--include-personal"},
		{"record", "add", "personal", "note.md", "--kind", "note", "--body", "hi"},
		{"record", "list", "personal"},
		{"spec", "put", "personal", "my-spec", "--body", "hi"},
		{"spec", "list", "personal"},
	} {
		if code := h.run(args...); code != 2 {
			t.Errorf("%v without --user: code=%d want 2 (stderr=%s)", args, code, h.stderr.String())
		}
	}

	// 3. Explicit personal + --user succeeds and forwards X-User header.
	if code := h.run("context", "hello", "-p", "personal", "--user", "alice"); code != 0 {
		t.Fatalf("context -p personal --user alice: code=%d stderr=%s", code, h.stderr.String())
	}
	req := srv.last()
	if got := req.Header.Get("X-User"); got != "alice" {
		t.Errorf("X-User = %q, want alice", got)
	}
	body := decodeBody(t, req)
	if body["project"] != "personal" {
		t.Errorf("project = %v, want personal", body["project"])
	}

	if code := h.run("context", "hello", "--include-personal", "--user", "alice"); code != 0 {
		t.Fatalf("context --include-personal --user alice: code=%d stderr=%s", code, h.stderr.String())
	}
	req = srv.last()
	if got := req.Header.Get("X-User"); got != "alice" {
		t.Errorf("X-User = %q, want alice", got)
	}
	body = decodeBody(t, req)
	if body["include_personal"] != true {
		t.Errorf("include_personal = %v, want true", body["include_personal"])
	}

	if code := h.run("record", "add", "personal", "note.md", "--kind", "note", "--body", "hi", "--user", "alice"); code != 0 {
		t.Fatalf("record add personal --user alice: code=%d stderr=%s", code, h.stderr.String())
	}
	if got := srv.last().Header.Get("X-User"); got != "alice" {
		t.Errorf("record add X-User = %q, want alice", got)
	}

	if code := h.run("spec", "put", "personal", "my-spec", "--body", "hi", "--user", "alice"); code != 0 {
		t.Fatalf("spec put personal --user alice: code=%d stderr=%s", code, h.stderr.String())
	}
	if got := srv.last().Header.Get("X-User"); got != "alice" {
		t.Errorf("spec put X-User = %q, want alice", got)
	}
}
