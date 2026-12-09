package cli

import (
	"strings"
	"testing"
)

func TestContextCommand(t *testing.T) {
	srv := newFakeServer(t)
	srv.on("POST", "/v1/context/query", canned{body: `{"cutoff_applied":true,"score_gap_1_2":0.4,"fallback_used":true,"fallback_mode":"rrf","items":[` +
		`{"node_type":"record","project":"DEMO","key_or_name":"decision-a","kind":"decision","title":"결정 A","score":0.91,"summary":"요약문","content":"본문 전체",` +
		`"superseded_by":{"node_type":"record","key_or_name":"decision-b"},"neighbors":[{"direction":"inbound","kind":"about","node_type":"issue","key_or_name":"DEMO-1","title":"이슈"}]}]}`})
	h := newHarness(t, srv, true)
	if code := h.run("context", "락", "경합", "-p", "demo", "--max-results", "2", "--cutoff", "0", "--type", "spec,record", "--no-global", "--include-superseded"); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, h.stderr)
	}
	body := decodeBody(t, srv.last())
	if body["query"] != "락 경합" || body["project"] != "demo" || body["max_results"] != float64(2) || body["include_global"] != false || body["include_superseded"] != true {
		t.Errorf("body = %v", body)
	}
	if v, ok := body["confidence_cutoff"]; !ok || v != float64(0) {
		t.Errorf("an explicit zero cutoff must be sent: %v", body)
	}
	for _, want := range []string{"결정 A", "score 0.910", "대체됨 → record decision-b", "← about issue DEMO-1", "본문 전체", "컷오프", "rrf"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, h.stdout.String())
		}
	}
	if code := h.run("context"); code != 2 {
		t.Errorf("missing query: code %d", code)
	}
}

func TestReadyEdgeSpecEpicCommands(t *testing.T) {
	srv := newFakeServer(t)
	srv.on("GET", "/v1/projects/DEMO/ready", canned{body: `{"items":[{"key":"DEMO-3","title":"할 일","type":"feature","status":"backlog","priority":"P1"}],"total":1,"offset":0}`})
	srv.on("GET", "/v1/edges/candidates", canned{body: `{"items":[{"id":7,"kind":"supersedes","source_type":"spec","source_key_or_name":"a","target_key_or_name":"b","confidence":0.8,"status":"candidate"}],"total":1,"offset":0}`})
	srv.on("POST", "/v1/edges/7/confirm", canned{body: `{"id":7,"kind":"supersedes","status":"confirmed"}`})
	srv.on("POST", "/v1/edges/8/reject", canned{body: `{"id":8,"kind":"related","status":"rejected"}`})
	srv.on("PUT", "/v1/projects/DEMO/specs/api", canned{body: `{"ingest_status":"done"}`})
	srv.on("POST", "/v1/projects/DEMO/records", canned{body: `{"ingest_status":"done"}`})
	srv.on("GET", "/v1/projects/DEMO/epics", canned{body: `{"items":[{"key":"E-1","title":"에픽","status":"open"}],"total":1,"offset":0}`})
	srv.on("PATCH", "/v1/epics/E-1", canned{body: `{"key":"E-1","status":"closed"}`})
	srv.on("PATCH", "/v1/milestones/4", canned{body: `{"id":4,"name":"m","status":"active"}`})
	h := newHarness(t, srv, true)
	h.app.TermWidth = 0

	run := func(want int, args ...string) {
		t.Helper()
		if code := h.run(args...); code != want {
			t.Fatalf("%v: code=%d stderr=%s", args, code, h.stderr)
		}
	}
	run(0, "ready", "DEMO", "--epic", "E-1", "--include-claimed", "--limit", "5")
	if q := srv.last().Query; q.Get("epic") != "E-1" || q.Get("include_claimed") != "true" || q.Get("limit") != "5" || !strings.Contains(h.stdout.String(), "DEMO-3") {
		t.Errorf("ready: %s / %s", q.Encode(), h.stdout.String())
	}
	run(0, "edge", "candidates", "-p", "DEMO", "--kind", "supersedes")
	if !strings.Contains(h.stdout.String(), "spec:a") || srv.last().Query.Get("kind") != "supersedes" {
		t.Errorf("candidates: %s", h.stdout.String())
	}
	run(0, "edge", "confirm", "7")
	if !strings.Contains(h.stdout.String(), "confirmed") {
		t.Errorf("confirm: %s", h.stdout.String())
	}
	run(0, "edge", "reject", "8")
	run(2, "edge", "confirm", "x")

	h.app.Stdin = strings.NewReader("# 본문")
	run(0, "spec", "put", "DEMO", "api", "--body-file", "-", "--title", "API", "--tags", "a,b", "--wait")
	if r := srv.last(); r.Query.Get("wait") != "true" || decodeBody(t, r)["content"] != "# 본문" {
		t.Errorf("spec put: %s %s", r.Query.Encode(), r.Body)
	}
	run(2, "spec", "put", "DEMO", "api")
	run(0, "record", "add", "DEMO", "note-1", "--kind", "decision", "--body", "내용")
	if r := srv.last(); r.Query.Has("wait") || decodeBody(t, r)["name"] != "note-1" {
		t.Errorf("record add: %s %s", r.Query.Encode(), r.Body)
	}
	run(2, "record", "add", "DEMO", "note-2", "--body", "x")

	run(0, "epic", "list", "-p", "DEMO")
	run(0, "epic", "close", "E-1")
	if decodeBody(t, srv.last())["status"] != "closed" {
		t.Errorf("epic close: %s", srv.last().Body)
	}
	run(0, "milestone", "start", "4")
	if decodeBody(t, srv.last())["status"] != "active" {
		t.Errorf("milestone start: %s", srv.last().Body)
	}
}

func TestRecordArchiveAndUnarchiveCLI(t *testing.T) {
	srv := newFakeServer(t)
	recArchived := `{"id":11,"project":"DEMO","name":"2026-10-01-1000-decision-old.md","kind":"decision","title":"Old","tags":[],"archived":true,"imported":false,"sha256":"abc","size_bytes":12,"created_at":"2026-10-01T00:00:00Z","created_by":"owner","updated_at":"2026-10-02T00:00:00Z","updated_by":"owner"}`
	recActive := `{"id":11,"project":"DEMO","name":"2026-10-01-1000-decision-old.md","kind":"decision","title":"Old","tags":[],"archived":false,"imported":false,"sha256":"abc","size_bytes":12,"created_at":"2026-10-01T00:00:00Z","created_by":"owner","updated_at":"2026-10-02T00:00:00Z","updated_by":"owner"}`
	srv.on("POST", "/v1/projects/DEMO/records/2026-10-01-1000-decision-old.md/archive", canned{body: recArchived})
	srv.on("DELETE", "/v1/projects/DEMO/records/2026-10-01-1000-decision-old.md/archive", canned{body: recActive})
	h := newHarness(t, srv, true)

	if code := h.run("record", "archive", "DEMO", "2026-10-01-1000-decision-old.md"); code != 0 {
		t.Fatalf("record archive: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "archived:") || !strings.Contains(h.stdout.String(), "yes") {
		t.Errorf("record archive text output: %s", h.stdout.String())
	}

	if code := h.run("record", "unarchive", "-p", "DEMO", "2026-10-01-1000-decision-old.md", "--json"); code != 0 {
		t.Fatalf("record unarchive --json: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), `"archived": false`) && !strings.Contains(h.stdout.String(), `"archived":false`) {
		t.Errorf("record unarchive json output: %s", h.stdout.String())
	}

	if code := h.run("record", "archive", "DEMO", "2026-10-01-1000-decision-old.md", "--fields", "name,archived"); code != 0 {
		t.Fatalf("record archive --fields: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), `"archived":true`) && !strings.Contains(h.stdout.String(), `"archived": true`) {
		t.Errorf("record archive --fields output: %s", h.stdout.String())
	}

	if code := h.run("record", "archive", "DEMO"); code != 2 {
		t.Errorf("record archive missing name: code=%d want 2", code)
	}
}

func TestEdgeAddCLI(t *testing.T) {
	srv := newFakeServer(t)
	srv.on("POST", "/v1/edges", canned{status: 201, body: `{"id":99,"source_type":"spec","source_id":5,"target_type":"record","target_id":11,"kind":"supersedes","origin":"explicit","status":"confirmed","created_at":"2026-10-02T00:00:00Z"}`})
	h := newHarness(t, srv, true)

	// Cross-type spec -> record with evidence & confidence.
	if code := h.run("edge", "add", "spec:DEMO/auth-spec", "supersedes", "record:DEMO/2026-10-01-1000-decision-old.md", "--evidence", "canonical spec", "--confidence", "0.95"); code != 0 {
		t.Fatalf("edge add spec->record: code=%d stderr=%s", code, h.stderr)
	}
	body := decodeBody(t, srv.last())
	if body["source_type"] != "spec" || body["source_key"] != "DEMO/auth-spec" ||
		body["kind"] != "supersedes" ||
		body["target_type"] != "record" || body["target_key"] != "DEMO/2026-10-01-1000-decision-old.md" ||
		body["evidence"] != "canonical spec" || body["confidence"] != float64(0.95) {
		t.Errorf("unexpected edge add body: %v", body)
	}
	if !strings.Contains(h.stdout.String(), "간선 99 (supersedes)") || !strings.Contains(h.stdout.String(), "[confirmed]") {
		t.Errorf("edge add output: %s", h.stdout.String())
	}

	// With -p flag and issue/epic targets + --json.
	if code := h.run("edge", "add", "-p", "DEMO", "record:note.md", "about", "issue:DEMO-7", "--json"); code != 0 {
		t.Fatalf("edge add record->issue: code=%d stderr=%s", code, h.stderr)
	}
	body = decodeBody(t, srv.last())
	if body["project"] != "DEMO" || body["source_key"] != "DEMO/note.md" || body["target_type"] != "issue" || body["target_key"] != "DEMO-7" {
		t.Errorf("unexpected -p edge add body: %v", body)
	}

	// Numeric IDs directly.
	if code := h.run("edge", "add", "epic:12", "related", "issue:34", "--fields", "id,status"); code != 0 {
		t.Fatalf("edge add numeric ids: code=%d stderr=%s", code, h.stderr)
	}
	body = decodeBody(t, srv.last())
	if body["source_type"] != "epic" || body["source_id"] != float64(12) || body["target_type"] != "issue" || body["target_id"] != float64(34) {
		t.Errorf("unexpected numeric edge add body: %v", body)
	}

	// Usage error cases.
	for _, bad := range [][]string{
		{"edge", "add", "spec:DEMO/a", "supersedes"},
		{"edge", "add", "badnode", "supersedes", "issue:DEMO-1"},
		{"edge", "add", "spec:only-slug", "supersedes", "issue:DEMO-1"},
		{"edge", "add", "issue:DEMO-1", "invalid_kind", "issue:DEMO-2"},
		{"edge", "add", "issue:DEMO-1", "related", "issue:DEMO-2", "--confidence", "1.5"},
	} {
		if code := h.run(bad...); code != 2 {
			t.Errorf("%v: code=%d want 2 (stderr=%s)", bad, code, h.stderr)
		}
	}
}
