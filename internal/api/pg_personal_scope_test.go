package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPGPersonalScopeHTTPContracts(t *testing.T) {
	h := newPGTestHandler(t)

	doReq := func(method, path string, body any, xUser string) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatalf("encode body: %v", err)
			}
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("X-Actor", "owner")
		req.Header.Set("X-Session-Id", "sess-personal-1")
		req.Header.Set("X-Client-Host", "test-host")
		if xUser != "" {
			req.Header.Set("X-User", xUser)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Missing X-User on personal record write -> 422.
	rec := doReq(http.MethodPost, "/v1/projects/personal/records", map[string]any{
		"name": "note1.md", "kind": "note", "title": "Note 1", "content": "hello personal",
	}, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("POST personal record without X-User: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2. Explicit X-User on personal record write -> 201, then GET -> 200.
	rec = doReq(http.MethodPost, "/v1/projects/personal/records", map[string]any{
		"name": "note1.md", "kind": "note", "title": "Note 1", "content": "hello personal",
	}, "alice")
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST personal record with X-User: status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodGet, "/v1/projects/personal/records/note1.md", nil, "alice")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET personal record with X-User: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Project-only writes on personal -> 422 (project_scope_required).
	for _, tc := range []struct {
		path string
		body map[string]any
	}{
		{"/v1/projects/personal/issues", map[string]any{"title": "Nope", "type": "feature", "priority": "P2"}},
		{"/v1/projects/personal/epics", map[string]any{"title": "Nope"}},
		{"/v1/projects/personal/milestones", map[string]any{"name": "Nope"}},
		{"/v1/projects/personal/messages", map[string]any{"title": "Nope", "body": "hi"}},
	} {
		rec = doReq(http.MethodPost, tc.path, tc.body, "alice")
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("POST %s: status=%d want 422 body=%s", tc.path, rec.Code, rec.Body.String())
		}
	}

	// 4. Context query with project=personal or include_personal=true without X-User -> 422.
	rec = doReq(http.MethodPost, "/v1/context/query", map[string]any{
		"query": "hello", "project": "personal",
	}, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("POST /v1/context/query personal without X-User: status=%d want 422 body=%s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/v1/context/query", map[string]any{
		"query": "hello", "include_personal": true,
	}, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("POST /v1/context/query include_personal without X-User: status=%d want 422 body=%s", rec.Code, rec.Body.String())
	}

	// 5. Context query with project=personal + explicit X-User -> 200.
	rec = doReq(http.MethodPost, "/v1/context/query", map[string]any{
		"query": "hello", "project": "personal",
	}, "alice")
	if rec.Code != http.StatusOK {
		t.Errorf("POST /v1/context/query personal with X-User: status=%d want 200 body=%s", rec.Code, rec.Body.String())
	}

	// 6. Edge candidates with project=personal: missing X-User -> 422, explicit X-User -> 200.
	rec = doReq(http.MethodGet, "/v1/edges/candidates?project=personal", nil, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("GET /v1/edges/candidates?project=personal without X-User: status=%d want 422 body=%s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodGet, "/v1/edges/candidates?project=personal", nil, "alice")
	if rec.Code != http.StatusOK {
		t.Errorf("GET /v1/edges/candidates?project=personal with X-User: status=%d want 200 body=%s", rec.Code, rec.Body.String())
	}

	// 7. Create a personal spec, then create edges using personal alias (project & key prefix).
	rec = doReq(http.MethodPut, "/v1/projects/personal/specs/my-spec", map[string]any{
		"kind": "spec", "title": "Personal Spec", "content": "# Personal Spec\n",
	}, "alice")
	if rec.Code != http.StatusCreated {
		t.Fatalf("PUT personal spec with X-User: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Missing X-User with personal key prefix -> 422.
	rec = doReq(http.MethodPost, "/v1/edges", map[string]any{
		"source_type": "spec",
		"source_key":  "personal/my-spec",
		"kind":        "supersedes",
		"target_type": "record",
		"target_key":  "personal/note1.md",
	}, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("POST /v1/edges personal key without X-User: status=%d want 422 body=%s", rec.Code, rec.Body.String())
	}

	// Missing X-User with project=personal -> 422.
	rec = doReq(http.MethodPost, "/v1/edges", map[string]any{
		"project":     "personal",
		"source_type": "spec",
		"source_key":  "my-spec",
		"kind":        "related",
		"target_type": "record",
		"target_key":  "note1.md",
	}, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("POST /v1/edges project=personal without X-User: status=%d want 422 body=%s", rec.Code, rec.Body.String())
	}

	// Explicit X-User with personal/ key prefix -> 201.
	rec = doReq(http.MethodPost, "/v1/edges", map[string]any{
		"source_type": "spec",
		"source_key":  "personal/my-spec",
		"kind":        "supersedes",
		"target_type": "record",
		"target_key":  "personal/note1.md",
	}, "alice")
	if rec.Code != http.StatusCreated {
		t.Errorf("POST /v1/edges personal key with X-User: status=%d want 201 body=%s", rec.Code, rec.Body.String())
	}

	// Explicit X-User with project=personal + unqualified names -> 201.
	rec = doReq(http.MethodPost, "/v1/edges", map[string]any{
		"project":     "personal",
		"source_type": "spec",
		"source_key":  "my-spec",
		"kind":        "related",
		"target_type": "record",
		"target_key":  "note1.md",
	}, "alice")
	if rec.Code != http.StatusCreated {
		t.Errorf("POST /v1/edges project=personal with X-User: status=%d want 201 body=%s", rec.Code, rec.Body.String())
	}
}
