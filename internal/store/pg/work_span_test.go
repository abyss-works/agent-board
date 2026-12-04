package pg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
)

func testSHA(prefix string) string {
	if len(prefix) >= 40 {
		return prefix[:40]
	}
	return prefix + strings.Repeat("0", 40-len(prefix))
}

func TestWorkSpanLifecycleParallelAndAuth(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	st.SetClock(func() time.Time { return now })

	if _, err := st.EnsureAgentActor(ctx, "worker2"); err != nil {
		t.Fatalf("EnsureAgentActor: %v", err)
	}

	trUser := Trace{Actor: "owner", SessionID: "s-owner", ClientHost: "host-user"}
	trA := Trace{Actor: "worker", SessionID: "s-a", ClientHost: "host-a", UserID: "owner", Model: "model-header-a"}
	trB := Trace{Actor: "worker2", SessionID: "s-b", ClientHost: "host-b", UserID: "owner", Model: "model-header-b"}

	if _, err := st.CreateProject(ctx, trUser, CreateProjectInput{Key: "WSP", Name: "Work Span"}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	issRes, err := st.CreateIssue(ctx, trUser, "WSP", CreateIssueInput{
		Title: "Parallel work", Body: "body", Type: model.TypeFeature, Priority: model.P1,
	})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	issueKey := issRes.Issue.Key

	// 1. Start span for session A with body model overriding Trace.Model.
	bodyModel := "model-body-override"
	spanA, err := st.StartWorkSpan(ctx, trA, issueKey, StartWorkSpanInput{Model: &bodyModel})
	if err != nil {
		t.Fatalf("StartWorkSpan A: %v", err)
	}
	if !spanA.Active || spanA.Issue != issueKey || spanA.Actor != "worker" || spanA.SessionID != "s-a" {
		t.Fatalf("spanA = %+v", spanA)
	}
	if spanA.Model == nil || *spanA.Model != bodyModel {
		t.Fatalf("spanA.Model = %v, want %q", spanA.Model, bodyModel)
	}
	if spanA.UserID == nil || *spanA.UserID != "owner" {
		t.Fatalf("spanA.UserID = %v, want owner", spanA.UserID)
	}

	// Duplicate open span for same (issue_id, session_pk) returns ErrSpanAlreadyOpen.
	if _, err := st.StartWorkSpan(ctx, trA, issueKey, StartWorkSpanInput{}); !errors.Is(err, ErrSpanAlreadyOpen) {
		t.Fatalf("duplicate StartWorkSpan err = %v, want ErrSpanAlreadyOpen", err)
	}

	// 2. Parallel open span for session B with parent_span_id and header model fallback.
	now = now.Add(time.Minute)
	spanB, err := st.StartWorkSpan(ctx, trB, issueKey, StartWorkSpanInput{ParentSpanID: &spanA.ID})
	if err != nil {
		t.Fatalf("StartWorkSpan B: %v", err)
	}
	if !spanB.Active || spanB.ParentSpanID == nil || *spanB.ParentSpanID != spanA.ID {
		t.Fatalf("spanB = %+v", spanB)
	}
	if spanB.Model == nil || *spanB.Model != "model-header-b" {
		t.Fatalf("spanB.Model = %v, want model-header-b", spanB.Model)
	}

	// 3. Another agent cannot update or end spanA -> ErrSpanForbidden.
	ocDone := model.SpanOutcomeCompleted
	if _, err := st.UpdateWorkSpan(ctx, trB, spanA.ID, WorkSpanPatch{Outcome: &ocDone}); !errors.Is(err, ErrSpanForbidden) {
		t.Fatalf("cross-agent UpdateWorkSpan err = %v, want ErrSpanForbidden", err)
	}

	// 4. Owner (session A) ends spanA with summary.
	now = now.Add(time.Minute)
	sumA := "Finished implementation"
	endedA, err := st.UpdateWorkSpan(ctx, trA, spanA.ID, WorkSpanPatch{
		Outcome: &ocDone,
		Summary: Optional[string]{Set: true, Value: &sumA},
	})
	if err != nil {
		t.Fatalf("UpdateWorkSpan end A: %v", err)
	}
	if endedA.Active || endedA.EndedAt == nil || endedA.Outcome == nil || *endedA.Outcome != model.SpanOutcomeCompleted {
		t.Fatalf("endedA = %+v", endedA)
	}
	if endedA.Summary == nil || *endedA.Summary != sumA {
		t.Fatalf("endedA.Summary = %v, want %q", endedA.Summary, sumA)
	}

	// Re-ending an already ended span returns ErrSpanAlreadyEnded.
	if _, err := st.UpdateWorkSpan(ctx, trA, spanA.ID, WorkSpanPatch{Outcome: &ocDone}); !errors.Is(err, ErrSpanAlreadyEnded) {
		t.Fatalf("re-end UpdateWorkSpan err = %v, want ErrSpanAlreadyEnded", err)
	}

	// 5. User actor CAN end another agent's span (spanB).
	now = now.Add(time.Minute)
	ocHandoff := model.SpanOutcomeHandedOff
	endedB, err := st.UpdateWorkSpan(ctx, trUser, spanB.ID, WorkSpanPatch{Outcome: &ocHandoff})
	if err != nil {
		t.Fatalf("user UpdateWorkSpan end B: %v", err)
	}
	if endedB.Active || endedB.Outcome == nil || *endedB.Outcome != model.SpanOutcomeHandedOff {
		t.Fatalf("endedB = %+v", endedB)
	}

	// 6. Session A can start a new span after ending its previous one.
	now = now.Add(time.Minute)
	spanA2, err := st.StartWorkSpan(ctx, trA, issueKey, StartWorkSpanInput{})
	if err != nil {
		t.Fatalf("StartWorkSpan A2: %v", err)
	}
	if spanA2.ID == spanA.ID || !spanA2.Active {
		t.Fatalf("spanA2 = %+v", spanA2)
	}

	// 7. Issue counts reflect 3 spans, 0 commits.
	gotIssue, err := st.GetIssue(ctx, issueKey)
	if err != nil {
		t.Fatalf("GetIssue: %v", err)
	}
	if gotIssue.WorkSpanCount != 3 || gotIssue.GitCommitCount != 0 {
		t.Fatalf("issue counts = (%d, %d), want (3, 0)", gotIssue.WorkSpanCount, gotIssue.GitCommitCount)
	}
}

func TestWorkSpanGitRecordCapImmutabilityAndLookup(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	now := time.Date(2026, 12, 4, 13, 0, 0, 0, time.UTC)
	st.SetClock(func() time.Time { return now })

	trUser := Trace{Actor: "owner", SessionID: "s-owner", ClientHost: "host-user"}
	trA := Trace{Actor: "worker", SessionID: "s-git", ClientHost: "host-a", UserID: "owner", Model: "model-x"}

	if _, err := st.CreateProject(ctx, trUser, CreateProjectInput{Key: "WSP", Name: "Work Span"}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	ep, err := st.CreateEpic(ctx, trUser, "WSP", CreateEpicInput{Key: "WSP-E1", Title: "Epic One"})
	if err != nil {
		t.Fatalf("CreateEpic: %v", err)
	}
	issRes, err := st.CreateIssue(ctx, trUser, "WSP", CreateIssueInput{
		Title: "Git tracking", Body: "body", Type: model.TypeFeature, Priority: model.P1, EpicID: &ep.ID,
	})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	issueKey := issRes.Issue.Key

	span, err := st.StartWorkSpan(ctx, trA, issueKey, StartWorkSpanInput{})
	if err != nil {
		t.Fatalf("StartWorkSpan: %v", err)
	}

	// Initial base snapshot with remote URL normalized.
	base1 := testSHA("1111111")
	r1, err := st.RecordSpanGit(ctx, trA, span.ID, RecordSpanGitInput{
		Kind:    model.SpanGitKindWork,
		RepoID:  "https://github.com/example-org/sample-repo.git",
		Branch:  "feat/work-span",
		BaseSHA: base1,
	})
	if err != nil {
		t.Fatalf("RecordSpanGit initial: %v", err)
	}
	if r1.RepoID != "github.com/example-org/sample-repo" || r1.BaseSHA != base1 || r1.CommitCount != 0 {
		t.Fatalf("r1 = %+v", r1)
	}

	// Upsert with 205 commits and a different base_sha: base_sha must remain base1,
	// commits capped at 200, commit_count preserved at 205.
	base2 := testSHA("2222222")
	head1 := testSHA("abcdef1")
	commits := make([]RecordSpanGitCommitInput, 205)
	for i := 0; i < 205; i++ {
		commits[i] = RecordSpanGitCommitInput{
			SHA:          testSHA(fmt.Sprintf("%07x", 0xabc0000+i)),
			Subject:      fmt.Sprintf("feat: commit number %d", i),
			FilesChanged: i%5 + 1,
		}
	}
	r2, err := st.RecordSpanGit(ctx, trA, span.ID, RecordSpanGitInput{
		Kind:    model.SpanGitKindWork,
		RepoID:  "github.com/example-org/sample-repo",
		Branch:  "feat/work-span",
		BaseSHA: base2,
		HeadSHA: &head1,
		Commits: commits,
	})
	if err != nil {
		t.Fatalf("RecordSpanGit upsert: %v", err)
	}
	if r2.ID != r1.ID {
		t.Fatalf("expected upsert on same range ID %d, got %d", r1.ID, r2.ID)
	}
	if r2.BaseSHA != base1 {
		t.Fatalf("base_sha mutated: got %s, want immutable %s", r2.BaseSHA, base1)
	}
	if r2.HeadSHA == nil || *r2.HeadSHA != head1 {
		t.Fatalf("head_sha = %v, want %s", r2.HeadSHA, head1)
	}
	if r2.CommitCount != 205 {
		t.Fatalf("commit_count = %d, want 205", r2.CommitCount)
	}
	if len(r2.Commits) != model.MaxSpanRangeCommits {
		t.Fatalf("stored commits = %d, want %d", len(r2.Commits), model.MaxSpanRangeCommits)
	}

	// End span, then record integration_sha + kind='merged' on the ended span (allowed).
	ocDone := model.SpanOutcomeCompleted
	if _, err := st.UpdateWorkSpan(ctx, trA, span.ID, WorkSpanPatch{Outcome: &ocDone}); err != nil {
		t.Fatalf("UpdateWorkSpan end: %v", err)
	}
	intSHA := testSHA("deadbee")
	rMerged, err := st.RecordSpanGit(ctx, trA, span.ID, RecordSpanGitInput{
		Kind:           model.SpanGitKindMerged,
		RepoID:         "github.com/example-org/sample-repo",
		Branch:         "dev",
		BaseSHA:        base1,
		HeadSHA:        &intSHA,
		IntegrationSHA: &intSHA,
		Commits: []RecordSpanGitCommitInput{
			{SHA: intSHA, Subject: "merge: squash integration", FilesChanged: 4},
		},
	})
	if err != nil {
		t.Fatalf("RecordSpanGit merged on ended span: %v", err)
	}
	if rMerged.ID == r1.ID || rMerged.Kind != model.SpanGitKindMerged {
		t.Fatalf("rMerged = %+v", rMerged)
	}

	// Reverse lookup by 7-char commit SHA prefix.
	attrs, err := st.LookupCommit(ctx, "abc0005", "")
	if err != nil {
		t.Fatalf("LookupCommit commit: %v", err)
	}
	if len(attrs) != 1 || attrs[0].Issue != issueKey || attrs[0].EpicKey == nil || *attrs[0].EpicKey != "WSP-E1" || attrs[0].MatchedBy != "commit" {
		t.Fatalf("LookupCommit commit attrs = %+v", attrs)
	}

	// Reverse lookup by integration_sha prefix with repo filter.
	intOnlySHA := testSHA("feedfac")
	if _, err := st.RecordSpanGit(ctx, trA, span.ID, RecordSpanGitInput{
		Kind:           model.SpanGitKindWork,
		RepoID:         "github.com/example-org/sample-repo",
		Branch:         "feat/work-span",
		BaseSHA:        base1,
		IntegrationSHA: &intOnlySHA,
	}); err != nil {
		t.Fatalf("RecordSpanGit integration_sha update: %v", err)
	}
	intAttrs, err := st.LookupCommit(ctx, "feedfac", "github.com/example-org/sample-repo")
	if err != nil {
		t.Fatalf("LookupCommit integration_sha: %v", err)
	}
	if len(intAttrs) != 1 || intAttrs[0].MatchedBy != "integration_sha" || intAttrs[0].Issue != issueKey {
		t.Fatalf("LookupCommit integration_sha attrs = %+v", intAttrs)
	}

	// Wrong repo filter returns ErrNotFound.
	if _, err := st.LookupCommit(ctx, "feedfac", "local:other-repo"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LookupCommit wrong repo err = %v, want ErrNotFound", err)
	}

	// Epic rollup includes issue_key and issue_title and git_ranges.
	epicSpans, total, err := st.ListEpicSpans(ctx, ep.Key, WorkSpanFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListEpicSpans: %v", err)
	}
	if total != 1 || len(epicSpans) != 1 {
		t.Fatalf("ListEpicSpans total=%d len=%d", total, len(epicSpans))
	}
	if epicSpans[0].IssueKey != issueKey || epicSpans[0].IssueTitle != "Git tracking" || len(epicSpans[0].GitRanges) != 2 {
		t.Fatalf("epicSpans[0] = %+v", epicSpans[0])
	}

	// Session spans list.
	sessSpans, sessTotal, err := st.ListSessionSpans(ctx, "worker", "s-git", WorkSpanFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListSessionSpans: %v", err)
	}
	if sessTotal != 1 || len(sessSpans) != 1 || sessSpans[0].ID != span.ID {
		t.Fatalf("ListSessionSpans total=%d items=%+v", sessTotal, sessSpans)
	}

	// Issue counts reflect 1 span and 205 + 1 = 206 commits.
	gotIssue, err := st.GetIssue(ctx, issueKey)
	if err != nil {
		t.Fatalf("GetIssue: %v", err)
	}
	if gotIssue.WorkSpanCount != 1 || gotIssue.GitCommitCount != 206 {
		t.Fatalf("issue counts = (%d, %d), want (1, 206)", gotIssue.WorkSpanCount, gotIssue.GitCommitCount)
	}
}

func TestWorkSpanClaimAutoBridgeAllOutcomes(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	now := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)
	st.SetClock(func() time.Time { return now })

	if _, err := st.EnsureAgentActor(ctx, "worker2"); err != nil {
		t.Fatalf("EnsureAgentActor: %v", err)
	}

	trUser := Trace{Actor: "owner", SessionID: "s-owner", ClientHost: "host-user"}
	trA := Trace{Actor: "worker", SessionID: "s-a", ClientHost: "host-a", UserID: "owner", Model: "model-a"}
	trB := Trace{Actor: "worker2", SessionID: "s-b", ClientHost: "host-b", UserID: "owner", Model: "model-b"}

	if _, err := st.CreateProject(ctx, trUser, CreateProjectInput{Key: "BRG", Name: "Bridge"}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	makeIssue := func(title string, status model.IssueStatus) string {
		res, err := st.CreateIssue(ctx, trA, "BRG", CreateIssueInput{
			Title: title, Body: "## 배경\n테스트\n\n## 할 일\n검증\n\n## 완료 조건\n통과\n",
			Type: model.TypeFeature, Status: status, Priority: model.P1,
		})
		if err != nil {
			t.Fatalf("CreateIssue %s: %v", title, err)
		}
		return res.Issue.Key
	}

	// Case 1: CreateIssue(doing) auto-creates linked span; parallel independent span (claim_id=NULL) stays open on done.
	k1 := makeIssue("Create doing", model.StatusDoing)
	// Start independent parallel span for worker2.
	indSpan, err := st.StartWorkSpan(ctx, trB, k1, StartWorkSpanInput{})
	if err != nil {
		t.Fatalf("StartWorkSpan independent: %v", err)
	}
	spans1, _, err := st.ListIssueSpans(ctx, k1, WorkSpanFilter{})
	if err != nil {
		t.Fatalf("ListIssueSpans k1: %v", err)
	}
	if len(spans1) != 2 {
		t.Fatalf("k1 spans len = %d, want 2", len(spans1))
	}
	// Transition to done -> claim outcome=done -> linked span outcome=completed; independent span still active.
	now = now.Add(time.Minute)
	stDone := model.StatusDone
	if _, err := st.UpdateIssue(ctx, trA, k1, nil, IssuePatch{Status: &stDone}); err != nil {
		t.Fatalf("UpdateIssue done: %v", err)
	}
	spans1After, _, err := st.ListIssueSpans(ctx, k1, WorkSpanFilter{})
	if err != nil {
		t.Fatalf("ListIssueSpans k1 after: %v", err)
	}
	for _, sp := range spans1After {
		if sp.ID == indSpan.ID {
			if !sp.Active {
				t.Fatalf("independent span should remain active: %+v", sp)
			}
		} else {
			if sp.Active || sp.ClaimID == nil || sp.Outcome == nil || *sp.Outcome != model.SpanOutcomeCompleted {
				t.Fatalf("linked span after done = %+v, want completed", sp)
			}
		}
	}

	// Case 2: Explicit open span + ClaimIssue links claim_id idempotently; ReleaseIssueClaim(abandoned) -> span abandoned.
	k2 := makeIssue("Explicit then claim", model.StatusBacklog)
	preSpan, err := st.StartWorkSpan(ctx, trA, k2, StartWorkSpanInput{})
	if err != nil {
		t.Fatalf("StartWorkSpan pre: %v", err)
	}
	claim2, created, err := st.ClaimIssue(ctx, trA, k2, "starting")
	if err != nil || !created {
		t.Fatalf("ClaimIssue k2: created=%v err=%v", created, err)
	}
	linked2, err := st.GetWorkSpan(ctx, preSpan.ID)
	if err != nil {
		t.Fatalf("GetWorkSpan pre: %v", err)
	}
	if linked2.ClaimID == nil || *linked2.ClaimID != claim2.ID {
		t.Fatalf("preSpan should be linked to claim %d, got %+v", claim2.ID, linked2)
	}
	// Idempotent ClaimIssue by same session does not create duplicate span.
	if _, created2, err := st.ClaimIssue(ctx, trA, k2, "again"); err != nil || created2 {
		t.Fatalf("idempotent ClaimIssue: created=%v err=%v", created2, err)
	}
	if _, err := st.ReleaseIssueClaim(ctx, trA, k2, model.ClaimOutcomeAbandoned, nil); err != nil {
		t.Fatalf("ReleaseIssueClaim abandoned: %v", err)
	}
	after2, err := st.GetWorkSpan(ctx, preSpan.ID)
	if err != nil {
		t.Fatalf("GetWorkSpan after2: %v", err)
	}
	if after2.Active || after2.Outcome == nil || *after2.Outcome != model.SpanOutcomeAbandoned {
		t.Fatalf("after2 = %+v, want abandoned", after2)
	}

	// Case 3: Expired claim -> span expired, new claimant gets new linked span.
	k3 := makeIssue("Expiry", model.StatusDoing)
	spans3Before, _, _ := st.ListIssueSpans(ctx, k3, WorkSpanFilter{})
	if len(spans3Before) != 1 {
		t.Fatalf("spans3Before len = %d, want 1", len(spans3Before))
	}
	now = now.Add(model.SessionStaleAfter + time.Minute)
	if _, _, err := st.ClaimIssue(ctx, trB, k3, "takeover expired"); err != nil {
		t.Fatalf("ClaimIssue expired: %v", err)
	}
	old3, err := st.GetWorkSpan(ctx, spans3Before[0].ID)
	if err != nil {
		t.Fatalf("GetWorkSpan old3: %v", err)
	}
	if old3.Active || old3.Outcome == nil || *old3.Outcome != model.SpanOutcomeExpired {
		t.Fatalf("old3 = %+v, want expired", old3)
	}

	// Case 4: User takeover on active claim -> span taken_over.
	k4 := makeIssue("Takeover", model.StatusDoing)
	spans4Before, _, _ := st.ListIssueSpans(ctx, k4, WorkSpanFilter{})
	if len(spans4Before) != 1 {
		t.Fatalf("spans4Before len = %d, want 1", len(spans4Before))
	}
	now = now.Add(time.Minute)
	stBacklog := model.StatusBacklog
	if _, err := st.UpdateIssue(ctx, trUser, k4, nil, IssuePatch{Status: &stBacklog}); err != nil {
		t.Fatalf("user takeover UpdateIssue: %v", err)
	}
	old4, err := st.GetWorkSpan(ctx, spans4Before[0].ID)
	if err != nil {
		t.Fatalf("GetWorkSpan old4: %v", err)
	}
	if old4.Active || old4.Outcome == nil || *old4.Outcome != model.SpanOutcomeTakenOver {
		t.Fatalf("old4 = %+v, want taken_over", old4)
	}
}
