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
}
