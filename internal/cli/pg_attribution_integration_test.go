package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wsk0715/agent-board/internal/api"
	"github.com/wsk0715/agent-board/internal/model"
	pgstore "github.com/wsk0715/agent-board/internal/store/pg"
)

var cliPGTestDBSeq atomic.Int64

func newPGCLIHarness(t *testing.T) *harness {
	t.Helper()
	baseDSN := strings.TrimSpace(os.Getenv("AGB_TEST_PG_DSN"))
	if baseDSN == "" {
		t.Skip("AGB_TEST_PG_DSN not set")
	}
	u, err := url.Parse(baseDSN)
	if err != nil {
		t.Fatalf("parse AGB_TEST_PG_DSN: %v", err)
	}
	ctx := context.Background()
	dbName := fmt.Sprintf("agb_t_cli_%d_%d", os.Getpid(), cliPGTestDBSeq.Add(1))
	pool, err := pgxpool.New(ctx, baseDSN)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	if _, err := pool.Exec(ctx, `CREATE DATABASE `+dbName); err != nil {
		pool.Close()
		t.Fatalf("CREATE DATABASE %s: %v", dbName, err)
	}
	pool.Close()
	t.Cleanup(func() {
		p, err := pgxpool.New(context.Background(), baseDSN)
		if err != nil {
			return
		}
		defer p.Close()
		_, _ = p.Exec(context.Background(), `DROP DATABASE IF EXISTS `+dbName+` WITH (FORCE)`)
	})
	u.Path = "/" + dbName

	pgs, err := pgstore.Open(ctx, u.String(), 8)
	if err != nil {
		t.Fatalf("pgstore.Open: %v", err)
	}
	t.Cleanup(func() { _ = pgs.Close() })

	actors := []model.Actor{
		{ID: "owner", Kind: model.ActorUser},
		{ID: "claude", Kind: model.ActorAgent},
	}
	if err := pgs.EnsureActors(ctx, actors); err != nil {
		t.Fatalf("EnsureActors: %v", err)
	}
	const sharedToken = "test-shared-token-0123456789abcdef"
	handler := api.New(api.Options{
		Token:   sharedToken,
		Actors:  actors,
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		PGStore: pgs,
	})
	t.Cleanup(func() {
		if c, ok := handler.(io.Closer); ok {
			_ = c.Close()
		}
	})
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	env := map[string]string{
		"AGB_URL":         ts.URL,
		"AGB_TOKEN":       sharedToken,
		"AGB_ACTOR":       "owner",
		"AGB_SESSION_ID":  "owner-sess-1",
		"AGB_CLIENT_HOST": "devbox",
	}
	h := &harness{env: env, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	h.app = &App{
		Version:          "t",
		Getenv:           func(k string) string { return h.env[k] },
		Hostname:         func() (string, error) { return "devbox", nil },
		Now:              func() time.Time { return time.Now().UTC() },
		Location:         time.UTC,
		ConfigPath:       filepath.Join(t.TempDir(), "config.json"),
		HTTP:             ts.Client(),
		Stdin:            strings.NewReader(""),
		Stdout:           h.stdout,
		Stderr:           h.stderr,
		StdoutIsTerminal: true,
		TermWidth:        0,
	}
	return h
}

func TestPGActorRegistrySessionAttributionAndMCP(t *testing.T) {
	h := newPGCLIHarness(t)

	// 1. Actor registry lifecycle: create, list, disable, enable
	if code := h.run("actor", "create", "helper", "--kind", "agent"); code != 0 {
		t.Fatalf("actor create: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "helper") || !strings.Contains(h.stdout.String(), "true") {
		t.Errorf("actor create out:\n%s", h.stdout.String())
	}

	if code := h.run("actor", "disable", "helper"); code != 0 {
		t.Fatalf("actor disable: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "false") {
		t.Errorf("actor disable out:\n%s", h.stdout.String())
	}

	// Default list omits disabled actor; --include-inactive includes it.
	if code := h.run("actor", "list"); code != 0 {
		t.Fatalf("actor list: code=%d stderr=%s", code, h.stderr)
	}
	if strings.Contains(h.stdout.String(), "helper") {
		t.Errorf("default actor list should omit disabled helper:\n%s", h.stdout.String())
	}
	if code := h.run("actor", "list", "--include-inactive"); code != 0 {
		t.Fatalf("actor list --include-inactive: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "helper") {
		t.Errorf("--include-inactive should include helper:\n%s", h.stdout.String())
	}

	// Unregistered actor auto-registers on first request and appears in GET /v1/actors;
	// explicitly deactivated actor still gets 403 + agb actor enable hint.
	if code := h.run("--actor", "ghost", "whoami"); code != 0 {
		t.Fatalf("unregistered actor auto-register: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "ghost") {
		t.Errorf("auto-registered ghost whoami out:\n%s", h.stdout.String())
	}
	if code := h.run("actor", "list"); code != 0 {
		t.Fatalf("actor list after auto-register: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "ghost") {
		t.Errorf("actor list should include auto-registered ghost:\n%s", h.stdout.String())
	}
	if code := h.run("--actor", "helper", "whoami"); code != 1 || !strings.Contains(h.stderr.String(), "agb actor enable helper") {
		t.Errorf("inactive actor: code=%d stderr=%s", code, h.stderr)
	}

	if code := h.run("actor", "enable", "helper"); code != 0 {
		t.Fatalf("actor enable: code=%d stderr=%s", code, h.stderr)
	}

	// 2. Project, issue doing/done attribution, and session user_id
	if code := h.run("project", "create", "DEMO", "데모 프로젝트"); code != 0 {
		t.Fatalf("project create: code=%d stderr=%s", code, h.stderr)
	}
	if code := h.run("issue", "create", "-p", "DEMO", "-t", "사용자는 세션 귀속을 볼 수 있다", "--body", "설명"); code != 0 {
		t.Fatalf("issue create: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "created_session:") || !strings.Contains(h.stdout.String(), "owner/owner-sess-1 (devbox, user:owner)") {
		t.Errorf("issue create lacks created_session:\n%s", h.stdout.String())
	}

	if code := h.run("--session-id", "owner-sess-2", "issue", "update", "DEMO-1", "--status", "doing"); code != 0 {
		t.Fatalf("issue update doing: code=%d stderr=%s", code, h.stderr)
	}
	if code := h.run("issue", "show", "DEMO-1"); code != 0 {
		t.Fatalf("issue show: code=%d stderr=%s", code, h.stderr)
	}
	showOut := h.stdout.String()
	for _, want := range []string{
		"created_session:", "owner/owner-sess-1 (devbox, user:owner)",
		"claimed_session:", "owner/owner-sess-2 (devbox, user:owner)",
		"last_worked_session:", "owner/owner-sess-2 (devbox, user:owner)",
	} {
		if !strings.Contains(showOut, want) {
			t.Errorf("issue show lacks %q:\n%s", want, showOut)
		}
	}

	if code := h.run("project", "overview", "DEMO"); code != 0 {
		t.Fatalf("overview: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "owner/owner-sess-2 (devbox, user:owner)") {
		t.Errorf("overview doing table lacks claimed_session:\n%s", h.stdout.String())
	}

	if code := h.run("--session-id", "owner-sess-2", "issue", "update", "DEMO-1", "--status", "done"); code != 0 {
		t.Fatalf("issue update done: code=%d stderr=%s", code, h.stderr)
	}
	if code := h.run("issue", "show", "DEMO-1"); code != 0 {
		t.Fatalf("issue show done: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "completed_session:") || !strings.Contains(h.stdout.String(), "owner/owner-sess-2 (devbox, user:owner)") {
		t.Errorf("issue show done lacks completed_session:\n%s", h.stdout.String())
	}

	// 3. Records --session filter and spec attribution
	if code := h.run("--session-id", "rec-sess-a", "record", "add", "DEMO", "2026-12-03-1000-decision-a.md", "--kind", "decision", "--title", "결정 A", "--body", "본문 A"); code != 0 {
		t.Fatalf("record add a: code=%d stderr=%s", code, h.stderr)
	}
	if code := h.run("--session-id", "rec-sess-b", "record", "add", "DEMO", "2026-12-03-1001-decision-b.md", "--kind", "decision", "--title", "결정 B", "--body", "본문 B"); code != 0 {
		t.Fatalf("record add b: code=%d stderr=%s", code, h.stderr)
	}
	if code := h.run("record", "list", "DEMO", "--session", "owner/rec-sess-a"); code != 0 {
		t.Fatalf("record list --session: code=%d stderr=%s", code, h.stderr)
	}
	recOut := h.stdout.String()
	if !strings.Contains(recOut, "2026-12-03-1000-decision-a.md") || strings.Contains(recOut, "2026-12-03-1001-decision-b.md") {
		t.Errorf("record list --session filter mismatch:\n%s", recOut)
	}
	if !strings.Contains(recOut, "owner/rec-sess-a (devbox, user:owner)") {
		t.Errorf("record list lacks created_session:\n%s", recOut)
	}

	// 4. agb mcp 3-tier session resolution + pre-validation against real PG API
	mcpInput := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"agb_record_add","arguments":{"project":"DEMO","name":"2026-12-03-1002-decision-mcp-arg.md","kind":"decision","title":"MCP Arg","content":"body","session_id":"mcp-arg-sess"},"_meta":{"session_id":"mcp-meta-sess"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"agb_record_add","arguments":{"project":"DEMO","name":"2026-12-03-1003-decision-mcp-meta.md","kind":"decision","title":"MCP Meta","content":"body"},"_meta":{"session_id":"mcp-meta-sess"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"agb_record_add","arguments":{"project":"DEMO","name":"2026-12-03-1004-decision-bad.md","kind":"decision","title":"Bad","content":"body","session_id":"invalid session"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"agb_record_list","arguments":{"project":"DEMO","session":"owner/mcp-arg-sess"}}}`,
	}, "\n") + "\n"
	h.app.Stdin = strings.NewReader(mcpInput)
	h.app.StdoutIsTerminal = false
	if code := h.run("mcp"); code != 0 {
		t.Fatalf("agb mcp: code=%d stderr=%s", code, h.stderr)
	}
	lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("mcp returned %d lines, want 4:\n%s", len(lines), h.stdout.String())
	}
	var resp3 map[string]any
	if err := json.Unmarshal([]byte(lines[2]), &resp3); err != nil {
		t.Fatal(err)
	}
	if isErr, _ := resp3["result"].(map[string]any)["isError"].(bool); !isErr {
		t.Errorf("invalid session_id should be rejected as MCP tool error: %s", lines[2])
	}
	var resp4 map[string]any
	if err := json.Unmarshal([]byte(lines[3]), &resp4); err != nil {
		t.Fatal(err)
	}
	text4 := resp4["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text4, "2026-12-03-1002-decision-mcp-arg.md") || strings.Contains(text4, "2026-12-03-1003-decision-mcp-meta.md") || strings.Contains(text4, "2026-12-03-1004-decision-bad.md") {
		t.Errorf("mcp agb_record_list filter unexpected: %s", text4)
	}
	if !bytes.Contains([]byte(text4), []byte(`"session_id":"mcp-arg-sess"`)) {
		t.Errorf("mcp record missing attributed session_id mcp-arg-sess: %s", text4)
	}
}
