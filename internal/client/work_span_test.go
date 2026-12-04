package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientWithModelHeaderPropagation(t *testing.T) {
	var gotModels []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotModels = append(gotModels, r.Header.Get("X-Model"))
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":1}`)
	}))
	defer ts.Close()

	base := &Client{
		BaseURL:    ts.URL,
		Token:      "tok",
		Actor:      "claude",
		SessionID:  "s1",
		ClientHost: "devbox",
	}

	if _, err := base.GetWorkSpan(context.Background(), 1); err != nil {
		t.Fatalf("base GetWorkSpan: %v", err)
	}
	withModel := base.WithModel("claude-sonnet-4-6")
	if _, err := withModel.GetWorkSpan(context.Background(), 1); err != nil {
		t.Fatalf("withModel GetWorkSpan: %v", err)
	}
	// Original client must remain unchanged.
	if _, err := base.GetWorkSpan(context.Background(), 1); err != nil {
		t.Fatalf("base GetWorkSpan after WithModel: %v", err)
	}

	if len(gotModels) != 3 {
		t.Fatalf("got %d requests, want 3", len(gotModels))
	}
	if gotModels[0] != "" || gotModels[1] != "claude-sonnet-4-6" || gotModels[2] != "" {
		t.Fatalf("X-Model headers = %#v, want [\"\" \"claude-sonnet-4-6\" \"\"]", gotModels)
	}
}

func TestWorkSpanClientMethods(t *testing.T) {
	type reqCapture struct {
		method string
		uri    string
		model  string
		body   map[string]any
	}
	var got []reqCapture
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &m)
		}
		got = append(got, reqCapture{
			method: r.Method,
			uri:    r.URL.RequestURI(),
			model:  r.Header.Get("X-Model"),
			body:   m,
		})
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer ts.Close()

	c := &Client{
		BaseURL:    ts.URL,
		Token:      "tok",
		Actor:      "claude",
		SessionID:  "s1",
		ClientHost: "devbox",
		Model:      "gpt-5",
	}
	ctx := context.Background()

	if _, err := c.ListIssueSpans(ctx, "DEMO-1", Page{Limit: 10, Offset: 5}); err != nil {
		t.Fatalf("ListIssueSpans: %v", err)
	}
	if _, err := c.StartWorkSpan(ctx, "DEMO-1", map[string]any{"summary": "start"}); err != nil {
		t.Fatalf("StartWorkSpan: %v", err)
	}
	if _, err := c.GetWorkSpan(ctx, 42); err != nil {
		t.Fatalf("GetWorkSpan: %v", err)
	}
	if _, err := c.UpdateWorkSpan(ctx, 42, map[string]any{"outcome": "completed"}); err != nil {
		t.Fatalf("UpdateWorkSpan: %v", err)
	}
	if _, err := c.RecordSpanGit(ctx, 42, map[string]any{"kind": "work", "repo_id": "local:demo"}); err != nil {
		t.Fatalf("RecordSpanGit: %v", err)
	}
	if _, err := c.ListEpicSpans(ctx, "EPIC-1", Page{Limit: 20}); err != nil {
		t.Fatalf("ListEpicSpans: %v", err)
	}
	if _, err := c.ListSessionSpans(ctx, "claude", "sess-1", Page{Limit: 15, Offset: 2}); err != nil {
		t.Fatalf("ListSessionSpans: %v", err)
	}
	if _, err := c.LookupCommit(ctx, "abcdef1", "github.com/org/repo"); err != nil {
		t.Fatalf("LookupCommit: %v", err)
	}

	want := []struct {
		method string
		uri    string
	}{
		{http.MethodGet, "/v1/issues/DEMO-1/spans?limit=10&offset=5"},
		{http.MethodPost, "/v1/issues/DEMO-1/spans"},
		{http.MethodGet, "/v1/spans/42"},
		{http.MethodPatch, "/v1/spans/42"},
		{http.MethodPost, "/v1/spans/42/git"},
		{http.MethodGet, "/v1/epics/EPIC-1/spans?limit=20"},
		{http.MethodGet, "/v1/sessions/claude/sess-1/spans?limit=15&offset=2"},
		{http.MethodGet, "/v1/commits/abcdef1?repo=github.com%2Forg%2Frepo"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d requests, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].method != w.method || got[i].uri != w.uri {
			t.Errorf("req[%d] = %s %s, want %s %s", i, got[i].method, got[i].uri, w.method, w.uri)
		}
		if got[i].model != "gpt-5" {
			t.Errorf("req[%d] X-Model = %q, want gpt-5", i, got[i].model)
		}
	}
	if got[1].body["summary"] != "start" {
		t.Errorf("StartWorkSpan body = %v", got[1].body)
	}
	if got[3].body["outcome"] != "completed" {
		t.Errorf("UpdateWorkSpan body = %v", got[3].body)
	}
	if got[4].body["repo_id"] != "local:demo" {
		t.Errorf("RecordSpanGit body = %v", got[4].body)
	}
}
