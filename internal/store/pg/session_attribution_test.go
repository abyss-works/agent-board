package pg

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
)

func TestAllResourceSessionAttributionAndUserIDPropagation(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	now := base
	st.SetClock(func() time.Time { return now })

	// Two traces: user actor (user_id auto-resolved to "owner") and agent actor with explicit UserID="owner".
	trUser := Trace{Actor: "owner", SessionID: "s-owner-1", ClientHost: "host-user"}
	trAgentA := Trace{Actor: "worker", SessionID: "s-agent-a", ClientHost: "host-a", UserID: "owner"}
	trAgentB := Trace{Actor: "worker", SessionID: "s-agent-b", ClientHost: "host-b", UserID: "owner"}

	// 1. Project create + update
	proj, err := st.CreateProject(ctx, trAgentA, CreateProjectInput{Key: "ATR", Name: "Attribution"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if proj.CreatedSession == nil || proj.CreatedSession.Actor != "worker" || proj.CreatedSession.SessionID != "s-agent-a" ||
		proj.CreatedSession.Host != "host-a" || proj.CreatedSession.UserID == nil || *proj.CreatedSession.UserID != "owner" || proj.CreatedSession.Stale {
		t.Fatalf("CreateProject CreatedSession = %+v", proj.CreatedSession)
	}
	now = now.Add(time.Minute)
	newProjName := "Attribution Updated"
	projUpd, err := st.UpdateProject(ctx, trUser, proj.Key, ProjectPatch{Name: &newProjName})
	if err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	if projUpd.CreatedSession == nil || projUpd.CreatedSession.SessionID != "s-agent-a" {
		t.Fatalf("UpdateProject lost CreatedSession: %+v", projUpd.CreatedSession)
	}
	if projUpd.UpdatedSession == nil || projUpd.UpdatedSession.Actor != "owner" || projUpd.UpdatedSession.SessionID != "s-owner-1" ||
		projUpd.UpdatedSession.UserID == nil || *projUpd.UpdatedSession.UserID != "owner" {
		t.Fatalf("UpdateProject UpdatedSession = %+v", projUpd.UpdatedSession)
	}

	// 2. Epic create + update
	ep, err := st.CreateEpic(ctx, trAgentA, proj.Key, CreateEpicInput{Key: "ATR-E1", Title: "Epic One"})
	if err != nil {
		t.Fatalf("CreateEpic: %v", err)
	}
	if ep.CreatedSession == nil || ep.CreatedSession.SessionID != "s-agent-a" || ep.CreatedSession.UserID == nil || *ep.CreatedSession.UserID != "owner" {
		t.Fatalf("CreateEpic CreatedSession = %+v", ep.CreatedSession)
	}
	epTitle := "Epic One Revised"
	epUpd, err := st.UpdateEpic(ctx, trAgentB, ep.Key, EpicPatch{Title: &epTitle})
	if err != nil {
		t.Fatalf("UpdateEpic: %v", err)
	}
	if epUpd.UpdatedSession == nil || epUpd.UpdatedSession.SessionID != "s-agent-b" || epUpd.UpdatedSession.Host != "host-b" {
		t.Fatalf("UpdateEpic UpdatedSession = %+v", epUpd.UpdatedSession)
	}

	// 3. Milestone create + update
	ms, err := st.CreateMilestone(ctx, trAgentA, proj.Key, CreateMilestoneInput{Name: "v1.0", Status: model.MilestonePlanned})
	if err != nil {
		t.Fatalf("CreateMilestone: %v", err)
	}
	if ms.CreatedSession == nil || ms.CreatedSession.SessionID != "s-agent-a" {
		t.Fatalf("CreateMilestone CreatedSession = %+v", ms.CreatedSession)
	}
	msDesc := "Updated milestone"
	msUpd, err := st.UpdateMilestone(ctx, trAgentB, ms.ID, MilestonePatch{Description: &msDesc})
	if err != nil {
		t.Fatalf("UpdateMilestone: %v", err)
	}
	if msUpd.UpdatedSession == nil || msUpd.UpdatedSession.SessionID != "s-agent-b" {
		t.Fatalf("UpdateMilestone UpdatedSession = %+v", msUpd.UpdatedSession)
	}

	// 4. Issue create -> doing -> verify -> done
	validBody := "## 배경\n세션 귀속 검증\n\n## 할 일\n전 자원 귀속 기록\n\n## 완료 조건\n전 자원 귀속 확인\n"
	issRes, err := st.CreateIssue(ctx, trAgentA, proj.Key, CreateIssueInput{
		Title:             "Verify attribution",
		Body:              validBody,
		Type:              model.TypeFeature,
		Priority:          model.P1,
		VerificationState: model.VerificationPending,
	})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	if issRes.Issue.CreatedSession == nil || issRes.Issue.CreatedSession.SessionID != "s-agent-a" ||
		issRes.Issue.StatusChangedSession == nil || issRes.Issue.StatusChangedSession.SessionID != "s-agent-a" {
		t.Fatalf("CreateIssue session summaries = created:%+v status:%+v", issRes.Issue.CreatedSession, issRes.Issue.StatusChangedSession)
	}
	doing := model.StatusDoing
	issDoing, err := st.UpdateIssue(ctx, trAgentA, issRes.Issue.Key, nil, IssuePatch{Status: &doing})
	if err != nil {
		t.Fatalf("UpdateIssue(doing): %v", err)
	}
	if issDoing.Issue.ClaimedSession == nil || issDoing.Issue.ClaimedSession.SessionID != "s-agent-a" {
		t.Fatalf("expected ClaimedSession s-agent-a, got %+v", issDoing.Issue.ClaimedSession)
	}
	if issDoing.Issue.LastWorkedSession == nil || issDoing.Issue.LastWorkedSession.SessionID != "s-agent-a" {
		t.Fatalf("expected LastWorkedSession s-agent-a, got %+v", issDoing.Issue.LastWorkedSession)
	}
	verified, err := st.VerifyIssue(ctx, trUser, issRes.Issue.Key, nil)
	if err != nil {
		t.Fatalf("VerifyIssue: %v", err)
	}
	if verified.VerifiedSession == nil || verified.VerifiedSession.SessionID != "s-owner-1" {
		t.Fatalf("expected VerifiedSession s-owner-1, got %+v", verified.VerifiedSession)
	}
	done := model.StatusDone
	issDone, err := st.UpdateIssue(ctx, trAgentA, issRes.Issue.Key, nil, IssuePatch{Status: &done})
	if err != nil {
		t.Fatalf("UpdateIssue(done): %v", err)
	}
	if issDone.Issue.CompletedSession == nil || issDone.Issue.CompletedSession.SessionID != "s-agent-a" {
		t.Fatalf("expected CompletedSession s-agent-a, got %+v", issDone.Issue.CompletedSession)
	}
	if issDone.Issue.ClaimedSession != nil {
		t.Fatalf("expected ClaimedSession nil after done, got %+v", issDone.Issue.ClaimedSession)
	}

	// 5. Spec upsert + revision + archive
	specRes, err := st.UpsertSpec(ctx, trAgentA, proj.Key, "arch-spec", UpsertSpecInput{
		Title: "Arch Spec", Kind: "spec", Content: "# Arch\nInitial\n", ChangeSummary: "init",
	})
	if err != nil {
		t.Fatalf("UpsertSpec: %v", err)
	}
	if specRes.Spec.CreatedSession == nil || specRes.Spec.CreatedSession.SessionID != "s-agent-a" ||
		specRes.Spec.CreatedSession.UserID == nil || *specRes.Spec.CreatedSession.UserID != "owner" {
		t.Fatalf("UpsertSpec CreatedSession = %+v", specRes.Spec.CreatedSession)
	}
	revs, err := st.ListSpecRevisions(ctx, proj.Key, "arch-spec")
	if err != nil || len(revs) != 1 || revs[0].UserID == nil || *revs[0].UserID != "owner" {
		t.Fatalf("ListSpecRevisions = (%+v, %v)", revs, err)
	}
	specArch, err := st.SetSpecArchived(ctx, trAgentB, proj.Key, "arch-spec", true)
	if err != nil {
		t.Fatalf("SetSpecArchived: %v", err)
	}
	if specArch.UpdatedSession == nil || specArch.UpdatedSession.SessionID != "s-agent-b" {
		t.Fatalf("SetSpecArchived UpdatedSession = %+v", specArch.UpdatedSession)
	}

	// 6. Record create + archive + ListRecords session filter
	recA, err := st.CreateRecord(ctx, trAgentA, proj.Key, CreateRecordInput{
		Name: "2026-12-01-1000-decision-a.md", Kind: "decision", Title: "Decision A", Content: "# Decision A\n",
	})
	if err != nil {
		t.Fatalf("CreateRecord A: %v", err)
	}
	if recA.Record.CreatedSession == nil || recA.Record.CreatedSession.SessionID != "s-agent-a" {
		t.Fatalf("CreateRecord A CreatedSession = %+v", recA.Record.CreatedSession)
	}
	recB, err := st.CreateRecord(ctx, trAgentB, proj.Key, CreateRecordInput{
		Name: "2026-12-01-1001-decision-b.md", Kind: "decision", Title: "Decision B", Content: "# Decision B\n",
	})
	if err != nil {
		t.Fatalf("CreateRecord B: %v", err)
	}
	if _, err := st.SetRecordArchived(ctx, trUser, proj.Key, recB.Record.Name, true); err != nil {
		t.Fatalf("SetRecordArchived: %v", err)
	}
	recsByA, totalA, err := st.ListRecords(ctx, proj.Key, RecordFilter{SessionID: "s-agent-a"})
	if err != nil || totalA != 1 || len(recsByA) != 1 || recsByA[0].Name != recA.Record.Name {
		t.Fatalf("ListRecords(s-agent-a) = (%+v, total=%d, err=%v)", recsByA, totalA, err)
	}
	recsByUserArchived, totalU, err := st.ListRecords(ctx, proj.Key, RecordFilter{
		SessionActor:    "owner",
		SessionID:       "s-owner-1",
		IncludeArchived: true,
	})
	if err != nil || totalU != 1 || len(recsByUserArchived) != 1 || recsByUserArchived[0].Name != recB.Record.Name {
		t.Fatalf("ListRecords(owner/s-owner-1) = (%+v, total=%d, err=%v)", recsByUserArchived, totalU, err)
	}

	// 7. Message create + read + delete
	msg, err := st.CreateMessage(ctx, trAgentA, proj.Key, CreateMessageInput{
		To: "owner", Title: "Notice", Body: "Done work", TTL: "1h",
	})
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}
	if msg.UserID == nil || *msg.UserID != "owner" {
		t.Fatalf("CreateMessage UserID = %v, want owner", msg.UserID)
	}
	readAck, err := st.MarkMessageRead(ctx, trAgentB, msg.ID, "worker")
	if err != nil {
		t.Fatalf("MarkMessageRead: %v", err)
	}
	if readAck.UserID == nil || *readAck.UserID != "owner" || readAck.ReadHost != "host-b" {
		t.Fatalf("MarkMessageRead = %+v", readAck)
	}
	delMsg, err := st.DeleteMessage(ctx, trUser, msg.ID)
	if err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}
	if delMsg.DeletedSession == nil || delMsg.DeletedSession.SessionID != "s-owner-1" ||
		delMsg.DeletedHost == nil || *delMsg.DeletedHost != "host-user" {
		t.Fatalf("DeleteMessage = %+v", delMsg)
	}
	gotMsg, err := st.GetMessage(ctx, msg.ID)
	if err != nil {
		t.Fatalf("GetMessage: %v", err)
	}
	if gotMsg.DeletedSession == nil || gotMsg.DeletedSession.SessionID != "s-owner-1" ||
		gotMsg.DeletedHost == nil || *gotMsg.DeletedHost != "host-user" {
		t.Fatalf("GetMessage deleted attribution = %+v", gotMsg)
	}
	if len(gotMsg.Reads) != 1 || gotMsg.Reads[0].UserID == nil || *gotMsg.Reads[0].UserID != "owner" {
		t.Fatalf("GetMessage reads = %+v", gotMsg.Reads)
	}

	// 8. Verify session_pk and user_id directly across all 7 history tables in PostgreSQL.
	historyTables := []string{
		"activity",
		"document_activity",
		"resource_activity",
		"spec_revision",
		"message",
		"message_read",
		"issue_claim",
	}
	for _, tbl := range historyTables {
		var totalRows, nullSessPK, nullUserID int
		if err := st.Pool().QueryRow(ctx,
			`SELECT COUNT(*), COUNT(*) FILTER (WHERE session_pk IS NULL), COUNT(*) FILTER (WHERE user_id IS NULL) FROM `+tbl,
		).Scan(&totalRows, &nullSessPK, &nullUserID); err != nil {
			t.Fatalf("inspect %s: %v", tbl, err)
		}
		if totalRows == 0 || nullSessPK != 0 || nullUserID != 0 {
			t.Fatalf("table %s: total=%d null_session_pk=%d null_user_id=%d", tbl, totalRows, nullSessPK, nullUserID)
		}
	}

	// Verify issue_claim.client_host snapshot was persisted.
	var claimHost *string
	if err := st.Pool().QueryRow(ctx, `SELECT client_host FROM issue_claim ORDER BY id ASC LIMIT 1`).Scan(&claimHost); err != nil {
		t.Fatalf("query issue_claim.client_host: %v", err)
	}
	if claimHost == nil || *claimHost != "host-a" {
		t.Fatalf("issue_claim.client_host = %v, want host-a", claimHost)
	}
}

func TestUpdateIssueAutoClaimConflictsExpiryAndRelease(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	now := base
	st.SetClock(func() time.Time { return now })

	if err := st.EnsureActors(ctx, []model.Actor{
		{ID: "claude", Kind: model.ActorAgent},
		{ID: "codex", Kind: model.ActorAgent},
	}); err != nil {
		t.Fatal(err)
	}
	proj, err := st.CreateProject(ctx, trOwner, CreateProjectInput{Key: "CLM", Name: "Claims"})
	if err != nil {
		t.Fatal(err)
	}
	body := "## 배경\n점유 테스트\n\n## 할 일\n점유 상태 전이 실행\n\n## 완료 조건\n점유 전이 검증\n"
	trA := Trace{Actor: "claude", SessionID: "s-a", ClientHost: "host-a", UserID: "owner"}
	trB := Trace{Actor: "codex", SessionID: "s-b", ClientHost: "host-b", UserID: "owner"}
	trU := Trace{Actor: "owner", SessionID: "s-u", ClientHost: "host-u"}

	iss, err := st.CreateIssue(ctx, trA, proj.Key, CreateIssueInput{
		Title: "Claimed task", Body: body, Type: model.TypeFeature, Priority: model.P1,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Move to doing -> auto claim for claude/s-a.
	doing := model.StatusDoing
	if _, err := st.UpdateIssue(ctx, trA, iss.Issue.Key, nil, IssuePatch{Status: &doing}); err != nil {
		t.Fatalf("UpdateIssue(doing): %v", err)
	}

	// Another active agent cannot steal via doing or backlog -> ErrIssueClaimed.
	_, err = st.UpdateIssue(ctx, trB, iss.Issue.Key, nil, IssuePatch{Status: &doing})
	var cerr *ErrIssueClaimed
	if !errors.As(err, &cerr) || cerr.Actor != "claude" || cerr.SessionID != "s-a" {
		t.Fatalf("expected ErrIssueClaimed(claude/s-a), got %v", err)
	}

	// Put claude/s-a into waiting_input; advance 2 hours (>30m, <24h) -> still protected!
	waitState := model.SessionStateWaitingInput
	waitReason := "need decision"
	if _, err := st.UpdateSession(ctx, trA, "claude", "s-a", SessionPatch{
		State:       Optional[string]{Set: true, Value: &waitState},
		StateReason: Optional[string]{Set: true, Value: &waitReason},
	}); err != nil {
		t.Fatalf("UpdateSession(waiting): %v", err)
	}
	now = base.Add(2 * time.Hour)
	_, err = st.UpdateIssue(ctx, trB, iss.Issue.Key, nil, IssuePatch{Status: &doing})
	if !errors.As(err, &cerr) {
		t.Fatalf("expected waiting session protected at +2h, got %v", err)
	}

	// Advance past 24h waiting hold -> claude/s-a claim expires and codex/s-b takes over.
	now = base.Add(25 * time.Hour)
	resB, err := st.UpdateIssue(ctx, trB, iss.Issue.Key, nil, IssuePatch{Status: &doing})
	if err != nil {
		t.Fatalf("expected takeover after 24h waiting hold, got %v", err)
	}
	if resB.Issue.ClaimedSession == nil || resB.Issue.ClaimedSession.Actor != "codex" || resB.Issue.ClaimedSession.SessionID != "s-b" {
		t.Fatalf("expected codex/s-b claimed_session, got %+v", resB.Issue.ClaimedSession)
	}

	claims, total, err := st.CompatListIssueClaims(ctx, iss.Issue.Key, 10, 0)
	if err != nil || total != 2 {
		t.Fatalf("CompatListIssueClaims = (%+v, total=%d, err=%v)", claims, total, err)
	}
	if !claims[0].Active || claims[0].Actor != "codex" || claims[0].ClientHost == nil || *claims[0].ClientHost != "host-b" {
		t.Fatalf("latest claim = %+v", claims[0])
	}
	if claims[1].Active || claims[1].Outcome == nil || *claims[1].Outcome != model.ClaimOutcomeExpired {
		t.Fatalf("expired claim = %+v", claims[1])
	}

	// Advance 31m with non-waiting codex/s-b -> expires; claude/s-a re-acquires.
	now = now.Add(31 * time.Minute)
	if _, err := st.UpdateIssue(ctx, trA, iss.Issue.Key, nil, IssuePatch{Status: &doing}); err != nil {
		t.Fatalf("reclaim after 31m: %v", err)
	}

	// Review transition releases with outcome='done' and sets completed_session_id.
	review := model.StatusReview
	resRev, err := st.UpdateIssue(ctx, trA, iss.Issue.Key, nil, IssuePatch{Status: &review})
	if err != nil {
		t.Fatalf("UpdateIssue(review): %v", err)
	}
	if resRev.Issue.CompletedSession == nil || resRev.Issue.CompletedSession.SessionID != "s-a" || resRev.Issue.ClaimedSession != nil {
		t.Fatalf("after review: completed=%+v claimed=%+v", resRev.Issue.CompletedSession, resRev.Issue.ClaimedSession)
	}
	claims, _, err = st.CompatListIssueClaims(ctx, iss.Issue.Key, 10, 0)
	if err != nil || claims[0].Outcome == nil || *claims[0].Outcome != model.ClaimOutcomeDone {
		t.Fatalf("expected outcome=done on review, got %+v (%v)", claims, err)
	}

	// Re-enter doing then abandon via backlog, cancelled, deleted.
	for _, nextSt := range []model.IssueStatus{model.StatusBacklog, model.StatusCancelled, model.StatusDeleted} {
		if _, err := st.UpdateIssue(ctx, trA, iss.Issue.Key, nil, IssuePatch{Status: &doing}); err != nil {
			t.Fatalf("re-enter doing before %s: %v", nextSt, err)
		}
		reason := "stopping work"
		stCopy := nextSt
		var patch IssuePatch
		patch.Status = &stCopy
		if nextSt == model.StatusCancelled || nextSt == model.StatusDeleted {
			patch.StatusReason = &reason
		}
		resAb, err := st.UpdateIssue(ctx, trA, iss.Issue.Key, nil, patch)
		if err != nil {
			t.Fatalf("transition to %s: %v", nextSt, err)
		}
		if resAb.Issue.ClaimedSession != nil || resAb.Issue.CompletedSession != nil {
			t.Fatalf("after %s: claimed=%+v completed=%+v", nextSt, resAb.Issue.ClaimedSession, resAb.Issue.CompletedSession)
		}
		claims, _, err = st.CompatListIssueClaims(ctx, iss.Issue.Key, 1, 0)
		if err != nil || len(claims) != 1 || claims[0].Outcome == nil || *claims[0].Outcome != model.ClaimOutcomeAbandoned {
			t.Fatalf("after %s: expected outcome=abandoned, got %+v (%v)", nextSt, claims, err)
		}
	}

	// User actor can take over an active agent claim (outcome='taken_over').
	if _, err := st.UpdateIssue(ctx, trA, iss.Issue.Key, nil, IssuePatch{Status: &doing}); err != nil {
		t.Fatalf("re-enter doing for user takeover: %v", err)
	}
	resTakeover, err := st.UpdateIssue(ctx, trU, iss.Issue.Key, nil, IssuePatch{Status: &doing})
	if err != nil {
		t.Fatalf("user takeover: %v", err)
	}
	if resTakeover.Issue.ClaimedSession == nil || resTakeover.Issue.ClaimedSession.Actor != "owner" {
		t.Fatalf("expected owner claimed_session, got %+v", resTakeover.Issue.ClaimedSession)
	}
	claims, _, err = st.CompatListIssueClaims(ctx, iss.Issue.Key, 2, 0)
	if err != nil || len(claims) < 2 || claims[1].Outcome == nil || *claims[1].Outcome != model.ClaimOutcomeTakenOver {
		t.Fatalf("expected prior claim taken_over, got %+v (%v)", claims, err)
	}
}

func TestAddCommentUpdatesIssueMetadataAndLastWorkedSession(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	base := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	now := base
	st.SetClock(func() time.Time { return now })

	proj, err := st.CreateProject(ctx, trOwner, CreateProjectInput{Key: "CMT", Name: "Comments"})
	if err != nil {
		t.Fatal(err)
	}
	trA := Trace{Actor: "worker", SessionID: "s-c1", ClientHost: "host-1", UserID: "owner"}
	trB := Trace{Actor: "worker", SessionID: "s-c2", ClientHost: "host-2", UserID: "owner"}

	iss, err := st.CreateIssue(ctx, trOwner, proj.Key, CreateIssueInput{
		Title: "Comment sync test", Body: "body", Type: model.TypeFeature, Priority: model.P1,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Comment while backlog: updates updated_at/updated_by/updated_session_id, does NOT set last_worked_session_id.
	now = base.Add(5 * time.Minute)
	act1, err := st.AddComment(ctx, trA, iss.Issue.Key, AddCommentInput{Body: "backlog note"})
	if err != nil {
		t.Fatalf("AddComment(backlog): %v", err)
	}
	if act1.Activity.UserID == nil || *act1.Activity.UserID != "owner" {
		t.Fatalf("activity UserID = %v, want owner", act1.Activity.UserID)
	}
	got1, err := st.GetIssue(ctx, iss.Issue.Key)
	if err != nil {
		t.Fatal(err)
	}
	if !got1.UpdatedAt.Time().Equal(now) || got1.UpdatedBy != "worker" ||
		got1.UpdatedSession == nil || got1.UpdatedSession.SessionID != "s-c1" {
		t.Fatalf("after backlog comment: updated_at=%v updated_by=%q updated_session=%+v", got1.UpdatedAt, got1.UpdatedBy, got1.UpdatedSession)
	}
	if got1.LastWorkedSession != nil {
		t.Fatalf("backlog comment should not set last_worked_session, got %+v", got1.LastWorkedSession)
	}

	// Move to doing with trA, then comment with trB -> updates updated_* AND last_worked_session_id.
	now = base.Add(10 * time.Minute)
	doing := model.StatusDoing
	if _, err := st.UpdateIssue(ctx, trA, iss.Issue.Key, nil, IssuePatch{Status: &doing}); err != nil {
		t.Fatal(err)
	}
	now = base.Add(15 * time.Minute)
	if _, err := st.AddComment(ctx, trB, iss.Issue.Key, AddCommentInput{Body: "doing progress"}); err != nil {
		t.Fatalf("AddComment(doing): %v", err)
	}
	got2, err := st.GetIssue(ctx, iss.Issue.Key)
	if err != nil {
		t.Fatal(err)
	}
	if !got2.UpdatedAt.Time().Equal(now) || got2.UpdatedSession == nil || got2.UpdatedSession.SessionID != "s-c2" {
		t.Fatalf("after doing comment: updated_at=%v updated_session=%+v", got2.UpdatedAt, got2.UpdatedSession)
	}
	if got2.LastWorkedSession == nil || got2.LastWorkedSession.SessionID != "s-c2" {
		t.Fatalf("after doing comment: expected last_worked_session=s-c2, got %+v", got2.LastWorkedSession)
	}
}

func TestCompatDoingAndClaimsUniformLivenessAndActorIsolation(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	base := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	now := base
	st.SetClock(func() time.Time { return now })

	if err := st.EnsureActors(ctx, []model.Actor{
		{ID: "claude", Kind: model.ActorAgent},
		{ID: "codex", Kind: model.ActorAgent},
	}); err != nil {
		t.Fatal(err)
	}
	proj, err := st.CreateProject(ctx, trOwner, CreateProjectInput{Key: "LIV", Name: "Liveness"})
	if err != nil {
		t.Fatal(err)
	}
	body := "## 배경\n생존 판정\n\n## 할 일\n유예 시간 경과 확인\n\n## 완료 조건\n유예 확인\n"
	trClaude := Trace{Actor: "claude", SessionID: "shared-sid", ClientHost: "host-a", UserID: "owner"}
	trCodex := Trace{Actor: "codex", SessionID: "shared-sid", ClientHost: "host-b", UserID: "owner"}

	// Issue 1: open claim with waiting_user -> alive at +2h, stale at +25h.
	iss1, err := st.CreateIssue(ctx, trClaude, proj.Key, CreateIssueInput{
		Title: "Waiting claimed", Body: body, Type: model.TypeFeature, Priority: model.P1, Status: model.StatusDoing,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitState := model.SessionStateWaitingInput
	waitReason := "awaiting review"
	if _, err := st.UpdateSession(ctx, trClaude, "claude", "shared-sid", SessionPatch{
		State:       Optional[string]{Set: true, Value: &waitState},
		StateReason: Optional[string]{Set: true, Value: &waitReason},
	}); err != nil {
		t.Fatal(err)
	}

	now = base.Add(2 * time.Hour)
	ov2h, err := st.CompatOverview(ctx, proj.Key, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov2h.Doing.Items) != 1 || ov2h.Doing.Items[0].Holder.Stale {
		t.Fatalf("at +2h waiting doing item should not be stale: %+v", ov2h.Doing.Items)
	}
	claims2h, _, err := st.CompatListIssueClaims(ctx, iss1.Issue.Key, 10, 0)
	if err != nil || len(claims2h) != 1 || !claims2h[0].Active {
		t.Fatalf("at +2h waiting claim should be active: %+v (%v)", claims2h, err)
	}
	got2h, err := st.GetIssue(ctx, iss1.Issue.Key)
	if err != nil || got2h.ClaimedSession == nil || got2h.ClaimedSession.Stale {
		t.Fatalf("at +2h ClaimedSession should not be stale: %+v (%v)", got2h.ClaimedSession, err)
	}

	now = base.Add(25 * time.Hour)
	ov25h, err := st.CompatOverview(ctx, proj.Key, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov25h.Doing.Items) != 1 || !ov25h.Doing.Items[0].Holder.Stale {
		t.Fatalf("at +25h waiting doing item should be stale: %+v", ov25h.Doing.Items)
	}
	claims25h, _, err := st.CompatListIssueClaims(ctx, iss1.Issue.Key, 10, 0)
	if err != nil || len(claims25h) != 1 || claims25h[0].Active {
		t.Fatalf("at +25h waiting claim should be inactive: %+v (%v)", claims25h, err)
	}
	got25h, err := st.GetIssue(ctx, iss1.Issue.Key)
	if err != nil || got25h.ClaimedSession == nil || !got25h.ClaimedSession.Stale {
		t.Fatalf("at +25h ClaimedSession should be stale: %+v (%v)", got25h.ClaimedSession, err)
	}

	// Issue 2: fallback activity holder isolation when two actors share the same session_id.
	// claude moves iss2 to doing at T0, claim is explicitly released so compatDoing falls back
	// to activity; codex with the SAME session_id ("shared-sid") comments on iss2 at T0+3h.
	// compatDoing must report claude's last activity (T0 -> stale) rather than codex's (T0+3h).
	t0 := base.Add(30 * time.Hour)
	now = t0
	iss2, err := st.CreateIssue(ctx, trClaude, proj.Key, CreateIssueInput{
		Title: "Fallback isolation", Body: body, Type: model.TypeFeature, Priority: model.P1,
	})
	if err != nil {
		t.Fatal(err)
	}
	doing := model.StatusDoing
	if _, err := st.UpdateIssue(ctx, trClaude, iss2.Issue.Key, nil, IssuePatch{Status: &doing}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReleaseIssueClaim(ctx, trClaude, iss2.Issue.Key, model.ClaimOutcomeAbandoned, nil); err != nil {
		t.Fatal(err)
	}

	now = t0.Add(3 * time.Hour)
	if _, err := st.AddComment(ctx, trCodex, iss2.Issue.Key, AddCommentInput{Body: "other actor same session id"}); err != nil {
		t.Fatal(err)
	}
	now = t0.Add(3*time.Hour + 5*time.Minute)
	ovIso, err := st.CompatOverview(ctx, proj.Key, 10)
	if err != nil {
		t.Fatal(err)
	}
	var found *model.DoingItem
	for i := range ovIso.Doing.Items {
		if ovIso.Doing.Items[i].Key == iss2.Issue.Key {
			found = &ovIso.Doing.Items[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("missing %s in overview doing: %+v", iss2.Issue.Key, ovIso.Doing.Items)
	}
	if found.Holder.Source != model.HolderSourceActivity || found.Holder.Actor != "claude" || found.Holder.SessionID != "shared-sid" {
		t.Fatalf("unexpected fallback holder: %+v", found.Holder)
	}
	if !found.Holder.Stale || !found.Holder.LastActiveAt.Time().Equal(t0) {
		t.Fatalf("fallback holder contaminated by other actor's activity: LastActiveAt=%v (want %v) Stale=%v",
			found.Holder.LastActiveAt, t0, found.Holder.Stale)
	}
}

func TestPGSessionDerivedFieldsLastProjectConflictsAndEffectiveIssue(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	base := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
	now := base
	st.SetClock(func() time.Time { return now })

	if err := st.EnsureActors(ctx, []model.Actor{
		{ID: "claude", Kind: model.ActorAgent},
		{ID: "codex", Kind: model.ActorAgent},
	}); err != nil {
		t.Fatal(err)
	}

	projA, err := st.CreateProject(ctx, trOwner, CreateProjectInput{Key: "ALP", Name: "Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	projB, err := st.CreateProject(ctx, trOwner, CreateProjectInput{Key: "BET", Name: "Beta"})
	if err != nil {
		t.Fatal(err)
	}
	body := "## 배경\n세션 파생 필드\n\n## 완료 조건\n검증 완료\n"
	issA1, err := st.CreateIssue(ctx, trOwner, projA.Key, CreateIssueInput{Title: "A1", Body: body, Type: model.TypeFeature, Priority: model.P1})
	if err != nil {
		t.Fatal(err)
	}
	issB1, err := st.CreateIssue(ctx, trOwner, projB.Key, CreateIssueInput{Title: "B1", Body: body, Type: model.TypeFeature, Priority: model.P1})
	if err != nil {
		t.Fatal(err)
	}

	trA := Trace{Actor: "claude", SessionID: "s-alpha", ClientHost: "workstation", UserID: "owner"}
	trB := Trace{Actor: "codex", SessionID: "s-beta", ClientHost: "workstation", UserID: "owner"}

	// Create sessions via activity in ALP and BET.
	if _, err := st.AddComment(ctx, trA, issA1.Issue.Key, AddCommentInput{Body: "touched ALP"}); err != nil {
		t.Fatal(err)
	}
	now = base.Add(2 * time.Minute)
	if _, err := st.AddComment(ctx, trA, issB1.Issue.Key, AddCommentInput{Body: "moved to BET"}); err != nil {
		t.Fatal(err)
	}
	if err := st.TouchSession(ctx, trB, now); err != nil {
		t.Fatal(err)
	}

	// Set explicit session.issue_id = issA1, and same worktree+branch location on both sessions.
	wt := "/repo/worktree-1"
	br := "feat/shared"
	loc := &model.SessionLocation{Worktree: &wt, Branch: &br}
	issA1Key := issA1.Issue.Key
	if _, err := st.UpdateSession(ctx, trA, "claude", "s-alpha", SessionPatch{
		Issue:    Optional[string]{Set: true, Value: &issA1Key},
		Location: Optional[model.SessionLocation]{Set: true, Value: loc},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateSession(ctx, trB, "codex", "s-beta", SessionPatch{
		Location: Optional[model.SessionLocation]{Set: true, Value: loc},
	}); err != nil {
		t.Fatal(err)
	}

	// Acquire active claim on issB1 for claude/s-alpha -> Session.Issue must prioritize claimed issB1 over session.issue_id (issA1).
	if _, _, err := st.ClaimIssue(ctx, trA, issB1.Issue.Key, "active work"); err != nil {
		t.Fatal(err)
	}

	sessA, err := st.GetSession(ctx, "claude", "s-alpha")
	if err != nil {
		t.Fatal(err)
	}
	if sessA.ID <= 0 || sessA.UserID == nil || *sessA.UserID != "owner" {
		t.Fatalf("Session ID/UserID = (%d, %v)", sessA.ID, sessA.UserID)
	}
	if sessA.LastProject == nil || *sessA.LastProject != "BET" {
		t.Fatalf("LastProject = %v, want BET", sessA.LastProject)
	}
	if sessA.Issue == nil || *sessA.Issue != issB1.Issue.Key {
		t.Fatalf("active claim should take priority: Session.Issue = %v, want %s", sessA.Issue, issB1.Issue.Key)
	}
	if len(sessA.LocationConflicts) != 1 || sessA.LocationConflicts[0] != (model.SessionRef{Actor: "codex", SessionID: "s-beta"}) {
		t.Fatalf("LocationConflicts = %+v, want [codex/s-beta]", sessA.LocationConflicts)
	}

	// ListSessions filtered by project=BET must include claude/s-alpha and populate LocationConflicts.
	listed, total, err := st.ListSessions(ctx, SessionFilter{Project: "BET"})
	if err != nil || total < 1 {
		t.Fatalf("ListSessions(BET) = (%+v, total=%d, err=%v)", listed, total, err)
	}
	var foundA bool
	for _, s := range listed {
		if s.Actor == "claude" && s.SessionID == "s-alpha" {
			foundA = true
			if s.Issue == nil || *s.Issue != issB1.Issue.Key || len(s.LocationConflicts) != 1 {
				t.Fatalf("ListSessions item = %+v", s)
			}
		}
	}
	if !foundA {
		t.Fatalf("ListSessions(BET) missing claude/s-alpha: %+v", listed)
	}

	// Advance 31m -> both sessions expire; claude/s-alpha's Session.Issue reverts to explicit issA1 and LocationConflicts clears.
	now = base.Add(35 * time.Minute)
	sessAExpired, err := st.GetSession(ctx, "claude", "s-alpha")
	if err != nil {
		t.Fatal(err)
	}
	if sessAExpired.Issue == nil || *sessAExpired.Issue != issA1.Issue.Key {
		t.Fatalf("after claim expiry Session.Issue = %v, want fallback %s", sessAExpired.Issue, issA1.Issue.Key)
	}
	if len(sessAExpired.LocationConflicts) != 0 {
		t.Fatalf("stale session should have empty LocationConflicts, got %+v", sessAExpired.LocationConflicts)
	}
}
