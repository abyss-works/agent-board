package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wsk0715/agent-board/internal/client"
	"github.com/wsk0715/agent-board/internal/model"
)

func initTestGitRepo(t *testing.T, dir, remote string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-b", "main")
	runGit("config", "user.name", "Test User")
	runGit("config", "user.email", "test@example.com")
	if remote != "" {
		runGit("remote", "add", "origin", remote)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("init\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial commit")
	return runGit("rev-parse", "HEAD")
}

func commitFileInRepo(t *testing.T, dir, filename, content, subject string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, filename), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("add", filename)
	runGit("commit", "-m", subject)
	return runGit("rev-parse", "HEAD")
}

func TestCollectSpanReposMultiRepoAndPrivacySafeRepoID(t *testing.T) {
	ws := t.TempDir()
	repoA := filepath.Join(ws, "app")
	repoB := filepath.Join(ws, "Local_Tools")
	nonGit := filepath.Join(ws, "plain-dir")
	if err := os.MkdirAll(nonGit, 0o755); err != nil {
		t.Fatal(err)
	}

	baseA := initTestGitRepo(t, repoA, "https://user:secret-token@github.com/example-org/sample-app.git")
	baseB := initTestGitRepo(t, repoB, "")

	cfgJSON := `{"project":"DEMO","location":{"repos":["app","Local_Tools","plain-dir"]}}`
	if err := os.WriteFile(filepath.Join(ws, ".agb.json"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(ws); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	snaps, err := collectSpanRepos(nil)
	if err != nil {
		t.Fatalf("collectSpanRepos: %v", err)
	}
	if len(snaps) != 2 {
		t.Fatalf("got %d repos, want 2: %+v", len(snaps), snaps)
	}
	if snaps[0].RepoID != "github.com/example-org/sample-app" {
		t.Errorf("repoA repo_id = %q, want github.com/example-org/sample-app", snaps[0].RepoID)
	}
	if snaps[1].RepoID != "local:local_tools" {
		t.Errorf("repoB repo_id = %q, want local:local_tools", snaps[1].RepoID)
	}
	for _, s := range snaps {
		if strings.HasPrefix(s.RepoID, "/") || strings.Contains(s.RepoID, ws) || strings.Contains(s.RepoID, "secret-token") || strings.Contains(s.RepoID, "@") {
			t.Errorf("repo_id leaked path or credentials: %q", s.RepoID)
		}
		if _, _, ok := model.CleanSpanRepoID(s.RepoID); !ok {
			t.Errorf("repo_id %q failed model.CleanSpanRepoID", s.RepoID)
		}
	}
	if snaps[0].HeadSHA != baseA || snaps[1].HeadSHA != baseB {
		t.Errorf("base SHAs mismatch: got (%s, %s), want (%s, %s)", snaps[0].HeadSHA, snaps[1].HeadSHA, baseA, baseB)
	}

	// Add commits to repoA and verify rev-list collection.
	c1 := commitFileInRepo(t, repoA, "a.txt", "one\n", "feat: add a")
	c2 := commitFileInRepo(t, repoA, "b.txt", "two\n", "feat: add b")
	commits, count := collectSpanCommits(repoA, baseA, c2)
	if count != 2 || len(commits) != 2 {
		t.Fatalf("collectSpanCommits got count=%d len=%d, want 2", count, len(commits))
	}
	if commits[0].SHA != c1 || commits[0].Subject != "feat: add a" || commits[0].FilesChanged != 1 {
		t.Errorf("commit[0] = %+v", commits[0])
	}
	if commits[1].SHA != c2 || commits[1].Subject != "feat: add b" || commits[1].FilesChanged != 1 {
		t.Errorf("commit[1] = %+v", commits[1])
	}
	if commits[0].CommittedAt == nil || *commits[0].CommittedAt == "" {
		t.Errorf("commit[0].CommittedAt empty")
	}

	// Outside any git repository: returns empty slice without error.
	emptyDir := t.TempDir()
	if err := os.Chdir(emptyDir); err != nil {
		t.Fatal(err)
	}
	emptySnaps, err := collectSpanRepos(nil)
	if err != nil {
		t.Fatalf("collectSpanRepos outside git: %v", err)
	}
	if len(emptySnaps) != 0 {
		t.Fatalf("expected 0 snaps outside git, got %d", len(emptySnaps))
	}
}

func TestIssueTransitionsNoGitAndSQLite501Safety(t *testing.T) {
	ws := t.TempDir()
	_ = initTestGitRepo(t, ws, "https://github.com/example-org/sample-app.git")
	origWD, _ := os.Getwd()
	if err := os.Chdir(ws); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	var spanCalls int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/spans") {
			spanCalls++
			w.WriteHeader(http.StatusNotImplemented)
			io.WriteString(w, `{"error":{"code":"not_implemented","message":"PostgreSQL only","details":[{"reason":"postgres_required","message":"pg required"}]}}`)
			return
		}
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/v1/issues/DEMO-1":
			io.WriteString(w, `{"key":"DEMO-1","project":"DEMO","title":"t","type":"feature","status":"doing","priority":"P2","version":2,"created_at":"2026-12-04T00:00:00Z","updated_at":"2026-12-04T00:00:00Z","status_changed_at":"2026-12-04T00:00:00Z","status_changed_by":"owner","created_by":"owner","updated_by":"owner"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/issues/DEMO-1/claim":
			io.WriteString(w, `{"id":1,"issue":"DEMO-1","actor":"owner","session_id":"s1","claimed_at":"2026-12-04T00:00:00Z"}`)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/issues/DEMO-1/claim":
			io.WriteString(w, `{"id":1,"issue":"DEMO-1","actor":"owner","session_id":"s1","claimed_at":"2026-12-04T00:00:00Z","outcome":"abandoned"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(ts.Close)
	h := newHarness(t, nil, false)
	h.env["AGB_URL"] = ts.URL
	h.app.HTTP = ts.Client()

	// 1. With --no-git: zero /spans calls.
	if code := h.run("issue", "update", "DEMO-1", "--status", "doing", "--no-git"); code != 0 {
		t.Fatalf("issue update --no-git: code=%d stderr=%s", code, h.stderr)
	}
	if code := h.run("issue", "claim", "DEMO-1", "--no-git"); code != 0 {
		t.Fatalf("issue claim --no-git: code=%d stderr=%s", code, h.stderr)
	}
	if code := h.run("issue", "unclaim", "DEMO-1", "--no-git"); code != 0 {
		t.Fatalf("issue unclaim --no-git: code=%d stderr=%s", code, h.stderr)
	}
	if spanCalls != 0 {
		t.Fatalf("expected 0 /spans calls with --no-git, got %d", spanCalls)
	}

	// 2. Without --no-git against SQLite 501 server: issue transition still succeeds cleanly.
	if code := h.run("issue", "update", "DEMO-1", "--status", "doing"); code != 0 {
		t.Fatalf("issue update on 501 server failed: code=%d stderr=%s", code, h.stderr)
	}
	if spanCalls == 0 {
		t.Fatalf("expected auto-snapshot to attempt /spans call without --no-git")
	}
	if strings.Contains(h.stderr.String(), "501") {
		t.Errorf("SQLite 501 should be silently ignored, stderr=%s", h.stderr)
	}
}

func TestPGWorkSpanLifecycleMultiRepoAndCommitShow(t *testing.T) {
	h := newPGCLIHarness(t)
	h.env["AGB_MODEL"] = "claude-sonnet-4-6"

	ws := t.TempDir()
	repoA := filepath.Join(ws, "backend")
	repoB := filepath.Join(ws, "docs")
	baseA := initTestGitRepo(t, repoA, "https://user:secret@github.com/example-org/backend.git")
	baseB := initTestGitRepo(t, repoB, "")

	cfgJSON := `{"project":"DEMO","location":{"repos":["backend","docs"]}}`
	if err := os.WriteFile(filepath.Join(ws, ".agb.json"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(ws); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	// Create project, epic, and issue linked to epic.
	if code := h.run("project", "create", "DEMO", "Demo Project"); code != 0 {
		t.Fatalf("project create: code=%d stderr=%s", code, h.stderr)
	}
	if code := h.run("epic", "create", "-p", "DEMO", "--key", "DEMO-E1", "Work Span Epic"); code != 0 {
		t.Fatalf("epic create: code=%d stderr=%s", code, h.stderr)
	}
	if code := h.run("--json", "epic", "get", "DEMO-E1"); code != 0 {
		t.Fatalf("epic get: code=%d stderr=%s", code, h.stderr)
	}
	var ep model.Epic
	if err := json.Unmarshal(h.stdout.Bytes(), &ep); err != nil {
		t.Fatalf("decode epic: %v", err)
	}

	// Create issue and attach epic_id via PATCH.
	if code := h.run("--json", "issue", "create", "-p", "DEMO", "-t", "Multi-repo work span issue"); code != 0 {
		t.Fatalf("issue create: code=%d stderr=%s", code, h.stderr)
	}
	var iss model.Issue
	if err := json.Unmarshal(h.stdout.Bytes(), &iss); err != nil {
		t.Fatalf("decode issue: %v", err)
	}
	c := &client.Client{
		BaseURL:    h.env["AGB_URL"],
		Token:      h.env["AGB_TOKEN"],
		Actor:      h.env["AGB_ACTOR"],
		SessionID:  h.env["AGB_SESSION_ID"],
		ClientHost: h.env["AGB_CLIENT_HOST"],
		Model:      h.env["AGB_MODEL"],
		HTTP:       h.app.HTTP,
	}
	if _, err := c.PatchIssue(context.Background(), iss.Key, map[string]any{"epic_id": ep.ID}, ""); err != nil {
		t.Fatalf("PatchIssue epic_id: %v", err)
	}

	// 1. Transition to doing -> auto-opens work_span with X-Model and captures base_sha for BOTH repos.
	if code := h.run("issue", "update", iss.Key, "--status", "doing"); code != 0 {
		t.Fatalf("issue update doing: code=%d stderr=%s", code, h.stderr)
	}

	// Make commits in BOTH repos.
	shaA1 := commitFileInRepo(t, repoA, "handler.go", "package main\n", "feat: add handler")
	shaB1 := commitFileInRepo(t, repoB, "guide.md", "# guide\n", "docs: add guide")

	// 2. Complete via issue comment --status done -> auto-records head_sha + commits for BOTH repos.
	if code := h.run("issue", "comment", iss.Key, "--status", "done", "--body", "finished implementation"); code != 0 {
		t.Fatalf("issue comment done: code=%d stderr=%s", code, h.stderr)
	}

	// 3. Verify span list --issue JSON includes both repos, commits, model, and NO absolute paths.
	if code := h.run("--json", "span", "list", "--issue", iss.Key); code != 0 {
		t.Fatalf("span list --issue: code=%d stderr=%s", code, h.stderr)
	}
	rawSpans := h.stdout.String()
	if strings.Contains(rawSpans, ws) || strings.Contains(rawSpans, "secret") {
		t.Fatalf("span response leaked filesystem path or credentials:\n%s", rawSpans)
	}
	var spanList struct {
		Items []model.WorkSpan `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &spanList); err != nil {
		t.Fatalf("decode span list: %v", err)
	}
	if spanList.Total != 1 || len(spanList.Items) != 1 {
		t.Fatalf("spanList total=%d len=%d", spanList.Total, len(spanList.Items))
	}
	sp := spanList.Items[0]
	if sp.Model == nil || *sp.Model != "claude-sonnet-4-6" {
		t.Errorf("span model = %v, want claude-sonnet-4-6", sp.Model)
	}
	if sp.Outcome == nil || *sp.Outcome != model.SpanOutcomeCompleted {
		t.Errorf("span outcome = %v, want completed", sp.Outcome)
	}
	if len(sp.GitRanges) != 2 {
		t.Fatalf("git ranges len = %d, want 2: %+v", len(sp.GitRanges), sp.GitRanges)
	}
	byRepo := map[string]model.WorkSpanGitRange{}
	for _, r := range sp.GitRanges {
		byRepo[r.RepoID] = r
	}
	rA, okA := byRepo["github.com/example-org/backend"]
	rB, okB := byRepo["local:docs"]
	if !okA || !okB {
		t.Fatalf("missing expected repos in %+v", byRepo)
	}
	if rA.BaseSHA != baseA || rA.HeadSHA == nil || *rA.HeadSHA != shaA1 || rA.CommitCount != 1 {
		t.Errorf("repoA range = %+v", rA)
	}
	if rB.BaseSHA != baseB || rB.HeadSHA == nil || *rB.HeadSHA != shaB1 || rB.CommitCount != 1 {
		t.Errorf("repoB range = %+v", rB)
	}

	// 4. Verify span list --epic and --session.
	if code := h.run("span", "list", "--epic", "DEMO-E1"); code != 0 {
		t.Fatalf("span list --epic: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), iss.Key) {
		t.Errorf("epic span list missing issue key:\n%s", h.stdout)
	}
	if code := h.run("span", "list", "--session", "owner/owner-sess-1"); code != 0 {
		t.Fatalf("span list --session: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), iss.Key) {
		t.Errorf("session span list missing issue key:\n%s", h.stdout)
	}

	// 5. Verify agb commit show <7-char prefix> returns attribution.
	if code := h.run("commit", "show", shaA1[:7]); code != 0 {
		t.Fatalf("commit show: code=%d stderr=%s", code, h.stderr)
	}
	outCommit := h.stdout.String()
	for _, want := range []string{iss.Key, "DEMO-E1", "github.com/example-org/backend", "feat: add handler"} {
		if !strings.Contains(outCommit, want) {
			t.Errorf("commit show missing %q:\n%s", want, outCommit)
		}
	}

	// 6. Verify agb issue get and agb epic get display work span summary.
	if code := h.run("issue", "get", iss.Key); code != 0 {
		t.Fatalf("issue get: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "work_span_count") || !strings.Contains(h.stdout.String(), "git_commit_count") {
		t.Errorf("issue get missing span summary:\n%s", h.stdout)
	}
	if code := h.run("epic", "get", "DEMO-E1"); code != 0 {
		t.Fatalf("epic get: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "work_span_count") || !strings.Contains(h.stdout.String(), "git_commit_count") {
		t.Errorf("epic get missing span summary:\n%s", h.stdout)
	}

	// 7. Explicit span start -> span git --kind merged -> span end --outcome handed_off.
	if code := h.run("--json", "span", "start", iss.Key, "--summary", "follow-up", "--model", "gpt-5", "--no-git"); code != 0 {
		t.Fatalf("span start: code=%d stderr=%s", code, h.stderr)
	}
	var sp2 model.WorkSpan
	if err := json.Unmarshal(h.stdout.Bytes(), &sp2); err != nil {
		t.Fatalf("decode span start: %v", err)
	}
	if sp2.Model == nil || *sp2.Model != "gpt-5" {
		t.Errorf("explicit span model = %v, want gpt-5", sp2.Model)
	}
	if code := h.run("span", "git", iss.Key, "--kind", "merged", "--base", baseA, "--head", shaA1, "--integration-sha", shaA1, "--repo", repoA); code != 0 {
		t.Fatalf("span git: code=%d stderr=%s", code, h.stderr)
	}
	if code := h.run("span", "end", iss.Key, "--outcome", "handed_off", "--summary", "handoff ready", "--no-git"); code != 0 {
		t.Fatalf("span end: code=%d stderr=%s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "handed_off") {
		t.Errorf("span end output missing handed_off:\n%s", h.stdout)
	}
}
