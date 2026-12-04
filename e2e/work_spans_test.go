//go:build e2e

package e2e

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type epicItem struct {
	ID    int64  `json:"id"`
	Key   string `json:"key"`
	Title string `json:"title"`
}

type workSpanCommit struct {
	ID           int64   `json:"id"`
	RangeID      int64   `json:"range_id"`
	Seq          int     `json:"seq"`
	SHA          string  `json:"sha"`
	Subject      string  `json:"subject"`
	FilesChanged int     `json:"files_changed"`
	CommittedAt  *string `json:"committed_at"`
}

type workSpanGitRange struct {
	ID             int64            `json:"id"`
	SpanID         int64            `json:"span_id"`
	Kind           string           `json:"kind"`
	RepoID         string           `json:"repo_id"`
	Branch         string           `json:"branch"`
	BaseSHA        string           `json:"base_sha"`
	HeadSHA        *string          `json:"head_sha"`
	IntegrationSHA *string          `json:"integration_sha"`
	CommitCount    int              `json:"commit_count"`
	RecordedAt     string           `json:"recorded_at"`
	Commits        []workSpanCommit `json:"commits"`
}

type workSpan struct {
	ID           int64              `json:"id"`
	Issue        string             `json:"issue"`
	Actor        string             `json:"actor"`
	SessionID    string             `json:"session_id"`
	UserID       *string            `json:"user_id"`
	ClientHost   string             `json:"client_host"`
	Model        *string            `json:"model"`
	ClaimID      *int64             `json:"claim_id"`
	ParentSpanID *int64             `json:"parent_span_id"`
	StartedAt    string             `json:"started_at"`
	EndedAt      *string            `json:"ended_at"`
	Outcome      *string            `json:"outcome"`
	Summary      *string            `json:"summary"`
	Active       bool               `json:"active"`
	GitRanges    []workSpanGitRange `json:"git_ranges"`
}

type epicWorkSpan struct {
	workSpan
	IssueKey   string `json:"issue_key"`
	IssueTitle string `json:"issue_title"`
}

type commitAttribution struct {
	SHA           string  `json:"sha"`
	Subject       string  `json:"subject"`
	FilesChanged  int     `json:"files_changed"`
	MatchedBy     string  `json:"matched_by"`
	RepoID        string  `json:"repo_id"`
	Branch        string  `json:"branch"`
	Kind          string  `json:"kind"`
	RangeID       int64   `json:"range_id"`
	SpanID        int64   `json:"span_id"`
	Issue         string  `json:"issue"`
	EpicKey       *string `json:"epic_key"`
	Actor         string  `json:"actor"`
	SessionID     string  `json:"session_id"`
	ClientHost    string  `json:"client_host"`
	Model         *string `json:"model"`
	SpanStartedAt string  `json:"span_started_at"`
	SpanEndedAt   *string `json:"span_ended_at"`
	SpanOutcome   *string `json:"span_outcome"`
}

type commitLookupResponse struct {
	SHA   string              `json:"sha"`
	Items []commitAttribution `json:"items"`
	Total int                 `json:"total"`
}

func randomSHA(t testing.TB) string {
	t.Helper()
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("generate random SHA: %v", err)
	}
	return hex.EncodeToString(b)
}

func TestPGWorkSpansLifecycleAndCommitLookup(t *testing.T) {
	requirePG(t)

	// 1. Create project, epic, and issue belonging to the epic.
	p := createProject(t, "WS")
	epicKey := p.Key + "-E1"
	ep := decodeAs[epicItem](t, owner.do(t, "POST", "/v1/projects/"+p.Key+"/epics", map[string]any{
		"key":   epicKey,
		"title": "작업 구간 롤업 에픽",
	}), 201)
	if ep.Key != epicKey {
		t.Fatalf("epic key = %q, want %q", ep.Key, epicKey)
	}

	iss := decodeAs[issue](t, owner.do(t, "POST", "/v1/projects/"+p.Key+"/issues", map[string]any{
		"title":    "작업 구간 추적 이슈",
		"type":     "feature",
		"priority": "P1",
		"epic_id":  ep.ID,
	}), 201)

	// 2. Start a work span with X-Model header.
	worker := as("claude")
	worker.session = "e2e-span-" + strings.ToLower(runID)
	modelName := "claude-sonnet-4-6"

	startResp := worker.do(t, "POST", "/v1/issues/"+iss.Key+"/spans", map[string]any{
		"summary": "E2E 작업 구간 시작",
	}, http.Header{"X-Model": {modelName}})
	sp := decodeAs[workSpan](t, startResp, 201)
	wantLoc := fmt.Sprintf("/v1/spans/%d", sp.ID)
	if got := startResp.header.Get("Location"); got != wantLoc {
		t.Errorf("Location = %q, want %q", got, wantLoc)
	}
	if !sp.Active || sp.Issue != iss.Key || sp.Actor != worker.actor || sp.SessionID != worker.session {
		t.Fatalf("unexpected started span: %+v", sp)
	}
	if sp.Model == nil || *sp.Model != modelName {
		t.Fatalf("span model = %v, want %q", sp.Model, modelName)
	}
	wantTime(t, "started_at", sp.StartedAt)

	// 3. Record a work Git range with 2 commits, and verify privacy/format rejections.
	baseSHA := randomSHA(t)
	commit1SHA := randomSHA(t)
	commit2SHA := randomSHA(t)
	commit1Subject := "feat: add work span lifecycle"
	commit2Subject := "test: verify commit reverse lookup"
	spanGitPath := fmt.Sprintf("/v1/spans/%d/git", sp.ID)

	workRange := decodeAs[workSpanGitRange](t, worker.do(t, "POST", spanGitPath, map[string]any{
		"kind":     "work",
		"repo_id":  "https://github.com/example/demo.git",
		"branch":   "feat/work-span-e2e",
		"base_sha": baseSHA,
		"head_sha": commit2SHA,
		"commits": []map[string]any{
			{"sha": commit1SHA, "subject": commit1Subject, "files_changed": 3},
			{"sha": commit2SHA, "subject": commit2Subject, "files_changed": 2},
		},
	}), 200)
	if workRange.Kind != "work" || workRange.RepoID != "github.com/example/demo" {
		t.Fatalf("work range = %+v, want kind=work repo_id=github.com/example/demo", workRange)
	}
	if workRange.CommitCount != 2 || len(workRange.Commits) != 2 {
		t.Fatalf("work range commits = %d (count=%d), want 2", len(workRange.Commits), workRange.CommitCount)
	}

	absPathErr := wantError(t, worker.do(t, "POST", spanGitPath, map[string]any{
		"kind":     "work",
		"repo_id":  "/home/user/repo",
		"branch":   "feat/work-span-e2e",
		"base_sha": baseSHA,
	}), 422, "validation_failed")
	if !absPathErr.hasField("repo_id") {
		t.Errorf("absolute path error details = %+v, want field repo_id", absPathErr.Error.Details)
	}

	userinfoErr := wantError(t, worker.do(t, "POST", spanGitPath, map[string]any{
		"kind":     "work",
		"repo_id":  "https://tok@github.com/example/demo",
		"branch":   "feat/work-span-e2e",
		"base_sha": baseSHA,
	}), 422, "validation_failed")
	if !userinfoErr.hasField("repo_id") {
		t.Errorf("userinfo error details = %+v, want field repo_id", userinfoErr.Error.Details)
	}

	// 4. End the span with outcome=completed, then append a merged Git range post-completion.
	ended := decodeAs[workSpan](t, worker.do(t, "PATCH", fmt.Sprintf("/v1/spans/%d", sp.ID), map[string]any{
		"outcome": "completed",
		"summary": "E2E 작업 구간 완료",
	}), 200)
	if ended.Active || ended.EndedAt == nil || ended.Outcome == nil || *ended.Outcome != "completed" {
		t.Fatalf("ended span = %+v, want inactive with outcome=completed", ended)
	}
	wantTime(t, "ended_at", *ended.EndedAt)

	integrationSHA := randomSHA(t)
	mergedRange := decodeAs[workSpanGitRange](t, worker.do(t, "POST", spanGitPath, map[string]any{
		"kind":            "merged",
		"repo_id":         "github.com/example/demo",
		"branch":          "dev",
		"base_sha":        baseSHA,
		"integration_sha": integrationSHA,
	}), 200)
	if mergedRange.Kind != "merged" || mergedRange.IntegrationSHA == nil || *mergedRange.IntegrationSHA != integrationSHA {
		t.Fatalf("merged range = %+v, want kind=merged integration_sha=%s", mergedRange, integrationSHA)
	}

	// 5. Verify epic rollup includes the issue's work span.
	epicSpans := decodeAs[list[epicWorkSpan]](t, owner.do(t, "GET", "/v1/epics/"+ep.Key+"/spans", nil), 200)
	foundInEpic := false
	for _, it := range epicSpans.Items {
		if it.ID == sp.ID {
			foundInEpic = true
			if it.IssueKey != iss.Key || it.IssueTitle != iss.Title {
				t.Errorf("epic span issue = (%q, %q), want (%q, %q)", it.IssueKey, it.IssueTitle, iss.Key, iss.Title)
			}
			if len(it.GitRanges) != 2 {
				t.Errorf("epic span git_ranges len = %d, want 2", len(it.GitRanges))
			}
		}
	}
	if !foundInEpic {
		t.Fatalf("span %d not found in epic %s rollup: %+v", sp.ID, ep.Key, epicSpans.Items)
	}

	// 6. Verify session span listing returns the recorded span.
	sessSpans := decodeAs[list[workSpan]](t, owner.do(t, "GET", "/v1/sessions/"+worker.actor+"/"+worker.session+"/spans", nil), 200)
	if sessSpans.Total != 1 || len(sessSpans.Items) != 1 || sessSpans.Items[0].ID != sp.ID {
		t.Fatalf("session spans = %+v, want single span %d", sessSpans, sp.ID)
	}
	if len(sessSpans.Items[0].GitRanges) != 2 {
		t.Errorf("session span git_ranges len = %d, want 2", len(sessSpans.Items[0].GitRanges))
	}

	// 7. Reverse-lookup commit by 7-character SHA prefix and verify issue, epic, session, and subject.
	shortSHA := commit2SHA[:7]
	lookup := decodeAs[commitLookupResponse](t, owner.do(t, "GET", "/v1/commits/"+shortSHA, nil), 200)
	if lookup.SHA != shortSHA || lookup.Total < 1 {
		t.Fatalf("commit lookup = %+v, want sha=%q total>=1", lookup, shortSHA)
	}
	matched := false
	for _, it := range lookup.Items {
		if it.SHA != commit2SHA {
			continue
		}
		matched = true
		if it.MatchedBy != "commit" {
			t.Errorf("matched_by = %q, want commit", it.MatchedBy)
		}
		if it.Issue != iss.Key {
			t.Errorf("issue = %q, want %q", it.Issue, iss.Key)
		}
		if it.EpicKey == nil || *it.EpicKey != ep.Key {
			t.Errorf("epic_key = %v, want %q", it.EpicKey, ep.Key)
		}
		if it.Actor != worker.actor || it.SessionID != worker.session {
			t.Errorf("session = (%q, %q), want (%q, %q)", it.Actor, it.SessionID, worker.actor, worker.session)
		}
		if it.Subject != commit2Subject {
			t.Errorf("subject = %q, want %q", it.Subject, commit2Subject)
		}
		if it.SpanID != sp.ID || it.RepoID != "github.com/example/demo" {
			t.Errorf("span/repo = (%d, %q), want (%d, github.com/example/demo)", it.SpanID, it.RepoID, sp.ID)
		}
	}
	if !matched {
		t.Fatalf("commit %s not found in lookup items: %+v", commit2SHA, lookup.Items)
	}
}
