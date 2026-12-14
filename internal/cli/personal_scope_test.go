package cli

import "testing"

func TestPersonalScopeExplicitCLIEnforcement(t *testing.T) {
	srv := newFakeServer(t)
	srv.on("POST", "/v1/context/query", canned{body: `{"items":[]}`})
	srv.on("POST", "/v1/projects/personal/records", canned{body: `{"id":1,"project":"U123456789","name":"note.md"}`})
	srv.on("PUT", "/v1/projects/personal/specs/my-spec", canned{body: `{"id":1,"project":"U123456789","slug":"my-spec"}`})
	srv.on("POST", "/v1/projects/personal/documents/note.md/archive", canned{body: `{"project":"U123456789","name":"note.md","state":"archived","kind":"note","archived":true}`})
	srv.on("DELETE", "/v1/projects/personal/documents/note.md/archive", canned{body: `{"project":"U123456789","name":"note.md","state":"current","kind":"note","archived":false}`})
	srv.on("POST", "/v1/projects/personal/documents/note.md/relations", canned{body: `{"project":"U123456789","name":"note.md","state":"current","kind":"note"}`})
	srv.on("DELETE", "/v1/projects/personal/documents/note.md/relations", canned{body: `{"project":"U123456789","name":"note.md","state":"current","kind":"note"}`})
	srv.on("GET", "/v1/projects/personal/documents/note.md/activity", canned{body: `{"items":[],"total":0,"limit":50,"offset":0}`})
	srv.on("GET", "/v1/edges/candidates", canned{body: `{"items":[],"total":0,"limit":50,"offset":0}`})
	srv.on("POST", "/v1/edges", canned{body: `{"id":1,"kind":"related","status":"confirmed"}`})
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
		{"doc", "archive", "personal", "note.md"},
		{"doc", "unarchive", "personal", "note.md"},
		{"doc", "link", "personal", "note.md", "--related", "other.md"},
		{"doc", "unlink", "personal", "note.md", "--related", "other.md"},
		{"doc", "activity", "personal", "note.md"},
		{"edge", "candidates", "-p", "personal"},
		{"edge", "add", "spec:personal/my-spec", "related", "record:personal/note.md"},
		{"edge", "add", "-p", "personal", "spec:my-spec", "related", "record:note.md"},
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

	for _, args := range [][]string{
		{"doc", "archive", "personal", "note.md", "--user", "alice"},
		{"doc", "unarchive", "personal", "note.md", "--user", "alice"},
		{"doc", "link", "personal", "note.md", "--related", "other.md", "--user", "alice"},
		{"doc", "unlink", "personal", "note.md", "--related", "other.md", "--user", "alice"},
		{"doc", "activity", "personal", "note.md", "--user", "alice"},
		{"edge", "candidates", "-p", "personal", "--user", "alice"},
		{"edge", "add", "spec:personal/my-spec", "related", "record:personal/note.md", "--user", "alice"},
	} {
		if code := h.run(args...); code != 0 {
			t.Errorf("%v: code=%d want 0 (stderr=%s)", args, code, h.stderr.String())
			continue
		}
		if got := srv.last().Header.Get("X-User"); got != "alice" {
			t.Errorf("%v X-User = %q, want alice", args, got)
		}
	}
}
