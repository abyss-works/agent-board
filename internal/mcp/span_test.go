package mcp

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/wsk0715/agent-board/internal/client"
)

func TestWorkSpanToolsRegisteredAndTotalTen(t *testing.T) {
	res := serve(t, func(http.ResponseWriter, *http.Request) { t.Error("no HTTP call expected") },
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
	)
	tools := res[0]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 10 {
		t.Fatalf("tools count = %d, want 10", len(tools))
	}
	names := map[string]bool{}
	for _, raw := range tools {
		toolObj := raw.(map[string]any)
		name := toolObj["name"].(string)
		names[name] = true
		props := toolObj["inputSchema"].(map[string]any)["properties"].(map[string]any)
		if _, ok := props["session_id"]; !ok {
			t.Errorf("tool %s missing session_id property", name)
		}
	}
	for _, want := range []string{"agb_span_start", "agb_span_end", "agb_span_list"} {
		if !names[want] {
			t.Errorf("missing tool %s", want)
		}
	}
}

func TestWorkSpanToolsCallAPIAndSessionResolution(t *testing.T) {
	type reqCap struct {
		method    string
		uri       string
		sessionID string
		body      string
	}
	var got []reqCap
	h := func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, reqCap{
			method:    r.Method,
			uri:       r.URL.RequestURI(),
			sessionID: r.Header.Get("X-Session-Id"),
			body:      string(b),
		})
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}

	base := client.Client{Token: "t", Actor: "claude", SessionID: "proc-default", ClientHost: "devbox"}
	res := serveWithClient(t, base, h,
		callWithMeta(1, "agb_span_start",
			`{"issue":"DEMO-1","summary":"implement","model":"claude-sonnet-4-6","session_id":"arg-sess"}`,
			`{"session_id":"meta-sess"}`),
		callWithMeta(2, "agb_span_end",
			`{"span_id":7,"outcome":"completed","summary":"done"}`,
			`{"session_id":"meta-sess"}`),
		callWithMeta(3, "agb_span_list",
			`{"issue":"DEMO-1","limit":10}`,
			``),
		callWithMeta(4, "agb_span_list",
			`{"epic":"EPIC-1","offset":5}`,
			``),
		callWithMeta(5, "agb_span_list",
			`{"session":"claude/arg-sess","limit":20}`,
			``),
	)

	for i, r := range res {
		if text, isErr := resultText(t, r); isErr {
			t.Fatalf("call %d unexpected error: %s", i+1, text)
		}
	}

	want := []struct {
		method    string
		uri       string
		sessionID string
	}{
		{http.MethodPost, "/v1/issues/DEMO-1/spans", "arg-sess"},
		{http.MethodPatch, "/v1/spans/7", "meta-sess"},
		{http.MethodGet, "/v1/issues/DEMO-1/spans?limit=10", "proc-default"},
		{http.MethodGet, "/v1/epics/EPIC-1/spans?offset=5", "proc-default"},
		{http.MethodGet, "/v1/sessions/claude/arg-sess/spans?limit=20", "proc-default"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d requests, want %d: %#v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].method != w.method || got[i].uri != w.uri || got[i].sessionID != w.sessionID {
			t.Errorf("req[%d] = (%s %s sid=%s), want (%s %s sid=%s)",
				i, got[i].method, got[i].uri, got[i].sessionID, w.method, w.uri, w.sessionID)
		}
	}
	if !strings.Contains(got[0].body, `"model":"claude-sonnet-4-6"`) || !strings.Contains(got[0].body, `"summary":"implement"`) {
		t.Errorf("start body = %s", got[0].body)
	}
	if !strings.Contains(got[1].body, `"outcome":"completed"`) || !strings.Contains(got[1].body, `"summary":"done"`) {
		t.Errorf("end body = %s", got[1].body)
	}
}

func TestWorkSpanToolsRejectInvalidSessionAndArgsWithoutHTTPCall(t *testing.T) {
	httpCalls := 0
	h := func(w http.ResponseWriter, r *http.Request) {
		httpCalls++
		w.WriteHeader(http.StatusOK)
	}

	base := client.Client{Token: "t", Actor: "claude", SessionID: "proc-default", ClientHost: "devbox"}
	res := serveWithClient(t, base, h,
		// Invalid session_id in arg
		callWithMeta(1, "agb_span_start", `{"issue":"DEMO-1","session_id":"bad session!"}`, ``),
		// Invalid _meta.session_id
		callWithMeta(2, "agb_span_end", `{"span_id":1,"outcome":"completed"}`, `{"session_id":"../bad"}`),
		// Missing issue
		callWithMeta(3, "agb_span_start", `{}`, ``),
		// Invalid span_id
		callWithMeta(4, "agb_span_end", `{"span_id":0,"outcome":"completed"}`, ``),
		// Invalid outcome
		callWithMeta(5, "agb_span_end", `{"span_id":1,"outcome":"unknown"}`, ``),
		// span_list with no target
		callWithMeta(6, "agb_span_list", `{}`, ``),
		// span_list with multiple targets
		callWithMeta(7, "agb_span_list", `{"issue":"DEMO-1","epic":"EPIC-1"}`, ``),
		// span_list with malformed session target
		callWithMeta(8, "agb_span_list", `{"session":"only-one-part"}`, ``),
	)

	if httpCalls != 0 {
		t.Fatalf("expected 0 HTTP calls on validation errors, got %d", httpCalls)
	}
	for i, r := range res {
		text, isErr := resultText(t, r)
		if !isErr {
			t.Errorf("case %d: expected isError=true, got %q", i+1, text)
		}
		if !strings.Contains(text, "invalid argument") {
			t.Errorf("case %d: expected invalid argument error, got %q", i+1, text)
		}
	}
}
