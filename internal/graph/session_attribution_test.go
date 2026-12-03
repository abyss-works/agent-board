package graph

import (
	"context"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
	"github.com/wsk0715/agent-board/internal/store/pg"
)

func TestGraphEdgeSessionAttribution(t *testing.T) {
	st := openTestPGStore(t)
	ctx := context.Background()
	gs := NewStore(st.Pool())

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	now := base
	st.SetClock(func() time.Time { return now })
	gs.SetClock(func() time.Time { return now })

	trCreator := pg.Trace{Actor: "worker", SessionID: "s-edge-create", ClientHost: "host-a", UserID: "owner"}
	trDecider := pg.Trace{Actor: "owner", SessionID: "s-edge-decide", ClientHost: "host-b"}

	proj, err := st.CreateProject(ctx, trOwner, pg.CreateProjectInput{Key: "EDG", Name: "Edges"})
	if err != nil {
		t.Fatal(err)
	}
	rec1, err := st.CreateRecord(ctx, trOwner, proj.Key, pg.CreateRecordInput{
		Name: "2026-12-01-1000-decision-old.md", Kind: "decision", Title: "Old", Content: "Old rule",
	})
	if err != nil {
		t.Fatal(err)
	}
	rec2, err := st.CreateRecord(ctx, trOwner, proj.Key, pg.CreateRecordInput{
		Name: "2026-12-01-1001-decision-new.md", Kind: "decision", Title: "New", Content: "New rule",
	})
	if err != nil {
		t.Fatal(err)
	}
	ref1 := pg.NodeRef{Type: model.GraphNodeRecord, ID: rec1.Record.ID}
	ref2 := pg.NodeRef{Type: model.GraphNodeRecord, ID: rec2.Record.ID}

	// Inferred candidate supersedes edge with Trace.
	conf := 0.85
	cand, err := gs.UpsertInferredEdge(ctx, pg.UpsertEdgeInput{
		ProjectID:  proj.ID,
		Source:     ref2,
		Target:     &ref1,
		Kind:       model.EdgeKindSupersedes,
		Confidence: &conf,
		Trace:      &trCreator,
	})
	if err != nil {
		t.Fatalf("UpsertInferredEdge: %v", err)
	}
	if cand.CreatedBy == nil || *cand.CreatedBy != "worker" ||
		cand.CreatedSession == nil || cand.CreatedSession.SessionID != "s-edge-create" ||
		cand.CreatedSession.UserID == nil || *cand.CreatedSession.UserID != "owner" {
		t.Fatalf("candidate created attribution = by:%v sess:%+v", cand.CreatedBy, cand.CreatedSession)
	}

	// ListCandidatesPaged hydrates CreatedSession.
	cands, total, err := gs.ListCandidatesPaged(ctx, pg.CandidateFilter{Project: proj.Key})
	if err != nil || total != 1 || len(cands) != 1 || cands[0].CreatedSession == nil || cands[0].CreatedSession.SessionID != "s-edge-create" {
		t.Fatalf("ListCandidatesPaged = (%+v, total=%d, err=%v)", cands, total, err)
	}

	// ConfirmEdgeWithTrace records decided_by + decided_session_id.
	confirmed, err := gs.ConfirmEdgeWithTrace(ctx, trDecider, cand.ID)
	if err != nil {
		t.Fatalf("ConfirmEdgeWithTrace: %v", err)
	}
	if confirmed.DecidedBy == nil || *confirmed.DecidedBy != "owner" ||
		confirmed.DecidedSession == nil || confirmed.DecidedSession.SessionID != "s-edge-decide" {
		t.Fatalf("confirmed decided attribution = by:%v sess:%+v", confirmed.DecidedBy, confirmed.DecidedSession)
	}

	// Explicit related edge + RemoveEdgeWithTrace.
	exp, err := gs.UpsertExplicitEdge(ctx, pg.UpsertEdgeInput{
		ProjectID: proj.ID,
		Source:    ref1,
		Target:    &ref2,
		Kind:      model.EdgeKindRelated,
		Trace:     &trCreator,
	})
	if err != nil {
		t.Fatalf("UpsertExplicitEdge: %v", err)
	}
	if exp.CreatedSession == nil || exp.CreatedSession.SessionID != "s-edge-create" {
		t.Fatalf("explicit CreatedSession = %+v", exp.CreatedSession)
	}
	removed, err := gs.RemoveEdgeWithTrace(ctx, trDecider, exp.ID)
	if err != nil {
		t.Fatalf("RemoveEdgeWithTrace: %v", err)
	}
	if removed.Status != model.EdgeStatusRemoved || removed.DecidedSession == nil || removed.DecidedSession.SessionID != "s-edge-decide" {
		t.Fatalf("removed = %+v", removed)
	}

	// ListEdgesForSource hydrates both CreatedSession and DecidedSession.
	edges, err := gs.ListEdgesForSource(ctx, model.GraphNodeRecord, rec1.Record.ID)
	if err != nil || len(edges) != 1 {
		t.Fatalf("ListEdgesForSource = (%+v, %v)", edges, err)
	}
	if edges[0].CreatedSession == nil || edges[0].CreatedSession.SessionID != "s-edge-create" ||
		edges[0].DecidedSession == nil || edges[0].DecidedSession.SessionID != "s-edge-decide" {
		t.Fatalf("ListEdgesForSource sessions = created:%+v decided:%+v", edges[0].CreatedSession, edges[0].DecidedSession)
	}
}

func TestReadyIssuesUniformLivenessAndClaimedSession(t *testing.T) {
	st := openTestPGStore(t)
	ctx := context.Background()
	gs := NewStore(st.Pool())

	base := time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)
	now := base
	st.SetClock(func() time.Time { return now })
	gs.SetClock(func() time.Time { return now })

	proj, err := st.CreateProject(ctx, trOwner, pg.CreateProjectInput{Key: "RLV", Name: "Ready Liveness"})
	if err != nil {
		t.Fatal(err)
	}
	issNormal, err := st.CreateIssue(ctx, trOwner, proj.Key, pg.CreateIssueInput{
		Title: "Normal claimed", Type: model.TypeFeature, Priority: model.P0,
	})
	if err != nil {
		t.Fatal(err)
	}
	issWaiting, err := st.CreateIssue(ctx, trOwner, proj.Key, pg.CreateIssueInput{
		Title: "Waiting claimed", Type: model.TypeFeature, Priority: model.P1,
	})
	if err != nil {
		t.Fatal(err)
	}

	trNorm := pg.Trace{Actor: "worker", SessionID: "s-norm", ClientHost: "host-a", UserID: "owner"}
	trWait := pg.Trace{Actor: "worker", SessionID: "s-wait", ClientHost: "host-b", UserID: "owner"}
	if _, _, err := st.ClaimIssue(ctx, trNorm, issNormal.Issue.Key, "active"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ClaimIssue(ctx, trWait, issWaiting.Issue.Key, "waiting"); err != nil {
		t.Fatal(err)
	}
	waitState := model.SessionStateWaitingInput
	waitReason := "need input"
	if _, err := st.UpdateSession(ctx, trWait, "worker", "s-wait", pg.SessionPatch{
		State:       pg.Optional[string]{Set: true, Value: &waitState},
		StateReason: pg.Optional[string]{Set: true, Value: &waitReason},
	}); err != nil {
		t.Fatal(err)
	}

	// At T0: both are actively claimed -> excluded by default; IncludeClaimed shows ClaimedSession with Stale=false.
	items0, total0, err := gs.ReadyIssues(ctx, proj.ID, pg.ReadyFilter{})
	if err != nil || total0 != 0 || len(items0) != 0 {
		t.Fatalf("at T0 expected 0 unclaimed ready issues, got total=%d items=%+v err=%v", total0, items0, err)
	}
	with0, totalWith0, err := gs.ReadyIssues(ctx, proj.ID, pg.ReadyFilter{IncludeClaimed: true})
	if err != nil || totalWith0 != 2 || len(with0) != 2 {
		t.Fatalf("at T0 IncludeClaimed = (%+v, total=%d, err=%v)", with0, totalWith0, err)
	}
	if with0[0].ClaimedSession == nil || with0[0].ClaimedSession.SessionID != "s-norm" || with0[0].ClaimedSession.Stale ||
		with0[0].ClaimedSession.UserID == nil || *with0[0].ClaimedSession.UserID != "owner" {
		t.Fatalf("with0[0].ClaimedSession = %+v", with0[0].ClaimedSession)
	}

	// At +2h: s-norm (>30m) is expired -> issNormal becomes ready; s-wait (waiting_user <24h) remains claimed!
	now = base.Add(2 * time.Hour)
	items2h, total2h, err := gs.ReadyIssues(ctx, proj.ID, pg.ReadyFilter{})
	if err != nil || total2h != 1 || len(items2h) != 1 || items2h[0].Key != issNormal.Issue.Key || items2h[0].ClaimedBy != nil || items2h[0].ClaimedSession != nil {
		t.Fatalf("at +2h expected only %s unclaimed, got total=%d items=%+v err=%v", issNormal.Issue.Key, total2h, items2h, err)
	}
	with2h, _, err := gs.ReadyIssues(ctx, proj.ID, pg.ReadyFilter{IncludeClaimed: true})
	if err != nil || len(with2h) != 2 || with2h[1].Key != issWaiting.Issue.Key ||
		with2h[1].ClaimedSession == nil || with2h[1].ClaimedSession.SessionID != "s-wait" || with2h[1].ClaimedSession.Stale {
		t.Fatalf("at +2h IncludeClaimed waiting item = %+v err=%v", with2h, err)
	}

	// At +25h: s-wait (>24h waiting hold) also expires -> both issues are ready and unclaimed!
	now = base.Add(25 * time.Hour)
	items25h, total25h, err := gs.ReadyIssues(ctx, proj.ID, pg.ReadyFilter{})
	if err != nil || total25h != 2 || len(items25h) != 2 {
		t.Fatalf("at +25h expected both issues unclaimed, got total=%d items=%+v err=%v", total25h, items25h, err)
	}
	for _, it := range items25h {
		if it.ClaimedBy != nil || it.ClaimedSession != nil {
			t.Fatalf("at +25h expected nil claim on %s, got by=%v sess=%+v", it.Key, it.ClaimedBy, it.ClaimedSession)
		}
	}
}
