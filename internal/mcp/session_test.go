package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/wsk0715/agent-board/internal/client"
)

func serveWithClient(t *testing.T, baseClient client.Client, handler http.HandlerFunc, lines ...string) []map[string]any {
	t.Helper()
	ts := httptest.NewServer(handler)
	defer ts.Close()
	baseClient.BaseURL = ts.URL
	s := New(&baseClient, "test")
	var out bytes.Buffer
	if err := s.Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var res []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("bad line %q: %v", l, err)
		}
		res = append(res, m)
	}
	return res
}

func callWithMeta(id int, name, args, meta string) string {
	params := `{"name":"` + name + `","arguments":` + args
	if meta != "" {
		params += `,"_meta":` + meta
	}
	params += `}`
	b, _ := json.Marshal(id)
	return `{"jsonrpc":"2.0","id":` + string(b) + `,"method":"tools/call","params":` + params + `}`
}

func resultText(t *testing.T, resp map[string]any) (string, bool) {
	t.Helper()
	r, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("missing result in %v", resp)
	}
	isErr, _ := r["isError"].(bool)
	content := r["content"].([]any)
	return content[0].(map[string]any)["text"].(string), isErr
}

func TestAllToolsExposeSessionIDSchemaAndRecordList(t *testing.T) {
	res := serve(t, func(http.ResponseWriter, *http.Request) { t.Error("no HTTP call expected") },
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
	)
	tools := res[0]["result"].(map[string]any)["tools"].([]any)
	foundRecordList := false
	for _, raw := range tools {
		toolObj := raw.(map[string]any)
		name := toolObj["name"].(string)
		if name == "agb_record_list" {
			foundRecordList = true
		}
		schema := toolObj["inputSchema"].(map[string]any)
		props := schema["properties"].(map[string]any)
		if _, ok := props["session_id"]; !ok {
			t.Errorf("tool %s inputSchema missing session_id property", name)
		}
	}
	if !foundRecordList {
		t.Error("agb_record_list tool missing from tools/list")
	}
}

func TestSessionResolutionThreeTierPriority(t *testing.T) {
	type captured struct {
		method    string
		uri       string
		sessionID string
		body      string
	}
	var got []captured
	h := func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, captured{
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
		// 1. Argument session_id wins over _meta.session_id and process default
		callWithMeta(1, "agb_record_add",
			`{"project":"DEMO","name":"2026-12-01-1000-decision-x.md","kind":"decision","content":"body","session_id":"arg-sess-1"}`,
			`{"session_id":"meta-sess-1"}`),
		// 2. _meta.session_id wins over process default when argument session_id is omitted
		callWithMeta(2, "agb_spec_put",
			`{"project":"DEMO","slug":"api","content":"# spec"}`,
			`{"session_id":"meta-sess-2"}`),
		// 3. _meta.session_id also wins when argument session_id is null
		callWithMeta(3, "agb_context",
			`{"query":"test","session_id":null}`,
			`{"session_id":"meta-sess-3"}`),
		// 4. Process default is used when both are omitted (and previous calls must not have mutated it)
		callWithMeta(4, "agb_ready",
			`{"project":"DEMO"}`,
			``),
		// 5. agb_record_list passes ?session= filter separately from X-Session-Id header
		callWithMeta(5, "agb_record_list",
			`{"project":"DEMO","session":"codex/other-sess","kind":"decision","include_archived":true,"limit":10,"offset":5,"session_id":"caller-sess-5"}`,
			``),
	)

	if len(got) != 5 {
		t.Fatalf("captured %d calls, want 5: %+v", len(got), got)
	}
	for i, r := range res {
		if txt, isErr := resultText(t, r); isErr {
			t.Fatalf("call %d failed unexpectedly: %s", i+1, txt)
		}
	}

	wantSessions := []string{"arg-sess-1", "meta-sess-2", "meta-sess-3", "proc-default", "caller-sess-5"}
	for i, want := range wantSessions {
		if got[i].sessionID != want {
			t.Errorf("call %d X-Session-Id = %q, want %q", i+1, got[i].sessionID, want)
		}
	}

	// Ensure session_id did not leak into JSON bodies
	for _, idx := range []int{0, 1, 2} {
		if strings.Contains(got[idx].body, "session_id") {
			t.Errorf("call %d leaked session_id into body: %s", idx+1, got[idx].body)
		}
	}

	wantURI := "/v1/projects/DEMO/records?include_archived=true&kind=decision&limit=10&offset=5&session=codex%2Fother-sess"
	if got[4].method != "GET" || got[4].uri != wantURI {
		t.Errorf("agb_record_list request = %s %s, want GET %s", got[4].method, got[4].uri, wantURI)
	}
}

func TestSessionFallbackToCLIDateWhenClientSessionEmpty(t *testing.T) {
	var seenSession string
	h := func(w http.ResponseWriter, r *http.Request) {
		seenSession = r.Header.Get("X-Session-Id")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}
	base := client.Client{Token: "t", Actor: "claude", SessionID: "", ClientHost: "devbox"}
	res := serveWithClient(t, base, h, callWithMeta(1, "agb_ready", `{"project":"DEMO"}`, ``))
	if txt, isErr := resultText(t, res[0]); isErr {
		t.Fatalf("unexpected error: %s", txt)
	}
	if !regexp.MustCompile(`^cli-[0-9]{8}$`).MatchString(seenSession) {
		t.Errorf("fallback X-Session-Id = %q, want cli-YYYYMMDD", seenSession)
	}
}

func TestInvalidSessionIDRejectedBeforeWriteOrAPICall(t *testing.T) {
	calls := 0
	h := func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}

	tooLong := strings.Repeat("a", 129)
	base := client.Client{Token: "t", Actor: "claude", SessionID: "proc-default", ClientHost: "devbox"}
	res := serveWithClient(t, base, h,
		// Invalid argument session_id on write tool (empty string)
		callWithMeta(1, "agb_record_add", `{"project":"DEMO","name":"n.md","kind":"decision","content":"x","session_id":""}`, ``),
		// Invalid argument session_id on write tool (spaces)
		callWithMeta(2, "agb_spec_put", `{"project":"DEMO","slug":"api","content":"x","session_id":"bad session"}`, ``),
		// Invalid argument session_id on write tool (leading hyphen)
		callWithMeta(3, "agb_edge_decide", `{"id":1,"action":"confirm","session_id":"-leading"}`, ``),
		// Invalid argument session_id (> 128 chars)
		callWithMeta(4, "agb_record_add", `{"project":"DEMO","name":"n.md","kind":"decision","content":"x","session_id":"`+tooLong+`"}`, ``),
		// Non-string argument session_id
		callWithMeta(5, "agb_spec_put", `{"project":"DEMO","slug":"api","content":"x","session_id":123}`, ``),
		// Invalid _meta.session_id on write tool (slash not allowed in ValidSessionID)
		callWithMeta(6, "agb_record_add", `{"project":"DEMO","name":"n.md","kind":"decision","content":"x"}`, `{"session_id":"claude/bad"}`),
		// Empty _meta.session_id on read tool
		callWithMeta(7, "agb_context", `{"query":"q"}`, `{"session_id":""}`),
		// Non-string _meta.session_id
		callWithMeta(8, "agb_ready", `{"project":"DEMO"}`, `{"session_id":true}`),
	)

	if calls != 0 {
		t.Fatalf("invalid session_id reached the HTTP server %d times, want 0", calls)
	}
	for i, r := range res {
		txt, isErr := resultText(t, r)
		if !isErr {
			t.Errorf("case %d: expected isError=true, got ok: %s", i+1, txt)
		}
		if !strings.Contains(txt, "session_id") {
			t.Errorf("case %d: error text should mention session_id: %q", i+1, txt)
		}
	}

	// Invalid default client session_id is also rejected before reaching the server
	badBase := client.Client{Token: "t", Actor: "claude", SessionID: "bad session!", ClientHost: "devbox"}
	res2 := serveWithClient(t, badBase, h, callWithMeta(9, "agb_record_add", `{"project":"DEMO","name":"n.md","kind":"decision","content":"x"}`, ``))
	if calls != 0 {
		t.Fatalf("invalid default session_id reached server %d times, want 0", calls)
	}
	if txt, isErr := resultText(t, res2[0]); !isErr || !strings.Contains(txt, "session_id") {
		t.Errorf("invalid default session_id: isErr=%v txt=%q", isErr, txt)
	}
}

func TestActorRegistryErrorsIncludeActionHint(t *testing.T) {
	h := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/projects/DEMO/ready" {
			w.WriteHeader(422)
			io.WriteString(w, `{"error":{"code":"validation_failed","message":"요청 값이 규칙에 맞지 않습니다.","details":[{"field":"actor","reason":"actor_not_registered","message":"사전 등록되지 않은 행위자입니다."}]}}`)
			return
		}
		w.WriteHeader(403)
		io.WriteString(w, `{"error":{"code":"forbidden","message":"비활성화된 행위자입니다.","details":[{"field":"actor","reason":"actor_inactive","message":"비활성 상태인 행위자는 요청할 수 없습니다."}]}}`)
	}
	res := serve(t, h,
		call(1, "agb_ready", `{"project":"DEMO"}`),
		call(2, "agb_context", `{"query":"q"}`),
	)
	if txt, isErr := resultText(t, res[0]); !isErr || !strings.Contains(txt, "agb actor create") {
		t.Errorf("422 actor_not_registered hint missing: isErr=%v txt=%q", isErr, txt)
	}
	if txt, isErr := resultText(t, res[1]); !isErr || !strings.Contains(txt, "agb actor enable") {
		t.Errorf("403 actor_inactive hint missing: isErr=%v txt=%q", isErr, txt)
	}
}

func TestMCPWorksWithAuthModeNoneAndXUser(t *testing.T) {
	var gotAuth, gotActor, gotUser, gotSession string
	h := func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotActor = r.Header.Get("X-Actor")
		gotUser = r.Header.Get("X-User")
		gotSession = r.Header.Get("X-Session-Id")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"items":[]}`)
	}
	base := client.Client{
		Token:      "",
		Actor:      "mcpbot",
		User:       "alice",
		SessionID:  "mcp-none-1",
		ClientHost: "devbox",
	}
	res := serveWithClient(t, base, h, call(1, "agb_ready", `{"project":"DEMO"}`))
	if txt, isErr := resultText(t, res[0]); isErr {
		t.Fatalf("unexpected error: %s", txt)
	}
	if gotAuth != "" {
		t.Errorf("Authorization = %q, want empty in no-auth mode", gotAuth)
	}
	if gotActor != "mcpbot" || gotUser != "alice" || gotSession != "mcp-none-1" {
		t.Errorf("headers = actor:%q user:%q session:%q, want mcpbot/alice/mcp-none-1", gotActor, gotUser, gotSession)
	}
}
