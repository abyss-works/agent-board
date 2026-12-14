package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wsk0715/agent-board/internal/model"
)

func TestPGCreateEdgeByKeyCrossType(t *testing.T) {
	h, _ := newPGFullStackTestHandler(t, failingReranker{})
	req := func(method, path, body string, want int) []byte {
		t.Helper()
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		r.Header.Set("Authorization", "Bearer "+testToken)
		r.Header.Set("X-Actor", "owner")
		r.Header.Set("X-Session-Id", "edge-key-sess")
		r.Header.Set("X-Client-Host", "test-host")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: status=%d want=%d body=%s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}

	req("POST", "/v1/projects", `{"key":"EDK","name":"Edge Key Test"}`, http.StatusCreated)
	req("PUT", "/v1/projects/EDK/specs/arch-spec", `{"kind":"spec","title":"Arch Spec","content":"# Arch Spec\n"}`, http.StatusCreated)
	req("POST", "/v1/projects/EDK/records", `{"name":"2026-10-01-1000-decision-old.md","kind":"decision","title":"Old","content":"# Old\n"}`, http.StatusCreated)
	issRaw := req("POST", "/v1/projects/EDK/issues", `{"title":"Track edge","type":"feature","priority":"P2"}`, http.StatusCreated)
	var iss model.Issue
	if err := json.Unmarshal(issRaw, &iss); err != nil {
		t.Fatalf("decode issue: %v", err)
	}

	// Create spec -> record supersedes edge using source_key/target_key.
	edgeRaw := req("POST", "/v1/edges", `{
		"source_type":"spec",
		"source_key":"EDK/arch-spec",
		"kind":"supersedes",
		"target_type":"record",
		"target_key":"EDK/2026-10-01-1000-decision-old.md",
		"evidence":"spec replaces old decision"
	}`, http.StatusCreated)
	var edge model.Edge
	if err := json.Unmarshal(edgeRaw, &edge); err != nil {
		t.Fatalf("decode edge: %v", err)
	}
	if edge.Kind != model.EdgeKindSupersedes || edge.Status != model.EdgeStatusConfirmed {
		t.Fatalf("unexpected edge: %+v", edge)
	}

	// Verify CompatGetDocument sees the spec in superseded_by.
	docRaw := req("GET", "/v1/projects/EDK/documents/2026-10-01-1000-decision-old.md", "", http.StatusOK)
	var doc model.Document
	if err := json.Unmarshal(docRaw, &doc); err != nil {
		t.Fatalf("decode doc: %v", err)
	}
	if doc.State != model.StateSuperseded || len(doc.SupersededBy) != 1 || doc.SupersededBy[0] != "spec:arch-spec" {
		t.Fatalf("doc state=%s superseded_by=%v, want superseded [spec:arch-spec]", doc.State, doc.SupersededBy)
	}

	// Create record -> issue about edge using source_key/target_key.
	req("POST", "/v1/edges", `{
		"source_type":"record",
		"source_key":"EDK/2026-10-01-1000-decision-old.md",
		"kind":"about",
		"target_type":"issue",
		"target_key":"`+iss.Key+`"
	}`, http.StatusCreated)

	// Missing target returns 404.
	req("POST", "/v1/edges", `{
		"source_type":"spec",
		"source_key":"EDK/arch-spec",
		"kind":"related",
		"target_type":"record",
		"target_key":"EDK/does-not-exist.md"
	}`, http.StatusNotFound)
}
