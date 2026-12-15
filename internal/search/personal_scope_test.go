package search

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/wsk0715/agent-board/internal/ingest"
	"github.com/wsk0715/agent-board/internal/model"
	"github.com/wsk0715/agent-board/internal/store/pg"
)

func boolPtr(b bool) *bool { return &b }

func TestValidateRequestPersonalScopeUnit(t *testing.T) {
	eng := NewEngine(EngineConfig{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})

	// Missing explicit user on project=personal fails validation.
	if _, err := eng.validateRequest(pg.ContextQueryRequest{
		Query: "hello", Project: "personal", UserID: "alice", UserIDExplicit: false,
	}); err == nil {
		t.Fatal("expected validation error for project=personal without explicit user")
	}

	// Missing explicit user on include_personal=true fails validation.
	if _, err := eng.validateRequest(pg.ContextQueryRequest{
		Query: "hello", IncludePersonal: boolPtr(true), UserID: "alice", UserIDExplicit: false,
	}); err == nil {
		t.Fatal("expected validation error for include_personal=true without explicit user")
	}

	// project=personal with explicit user defaults include_global=false.
	vq, err := eng.validateRequest(pg.ContextQueryRequest{
		Query: "hello", Project: "personal", UserID: "alice", UserIDExplicit: true,
	})
	if err != nil {
		t.Fatalf("validateRequest personal: %v", err)
	}
	if vq.includeGlobal {
		t.Errorf("personal project default includeGlobal = true, want false")
	}

	// project=personal with explicit include_global=true enables global.
	vq2, err := eng.validateRequest(pg.ContextQueryRequest{
		Query: "hello", Project: "personal", IncludeGlobal: boolPtr(true), UserID: "alice", UserIDExplicit: true,
	})
	if err != nil {
		t.Fatalf("validateRequest personal include_global=true: %v", err)
	}
	if !vq2.includeGlobal {
		t.Errorf("personal project explicit includeGlobal = false, want true")
	}
}

func TestContextEnginePersonalScopeConservativeIsolation(t *testing.T) {
	st := openSearchTestDB(t)
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	trAlice := pg.Trace{Actor: "agent1", SessionID: "s-1", ClientHost: "h-1", UserID: "alice", UserIDExplicit: true}
	if err := st.EnsureActors(ctx, []model.Actor{
		{ID: "owner", Kind: model.ActorUser, Active: true},
		{ID: "alice", Kind: model.ActorUser, Active: true},
		{ID: "agent1", Kind: model.ActorAgent, Active: true},
	}); err != nil {
		t.Fatalf("EnsureActors: %v", err)
	}
	if _, err := st.CreateProject(ctx, trAlice, pg.CreateProjectInput{Key: "ALPHA", Name: "Alpha"}); err != nil {
		t.Fatalf("CreateProject ALPHA: %v", err)
	}

	// Seed one record in ALPHA, one in GLOBAL, and one in alice's personal scope sharing a keyword.
	if _, err := st.CreateRecord(ctx, trAlice, "ALPHA", pg.CreateRecordInput{
		Name: "alpha-rec.md", Kind: "note", Title: "Alpha Zircon", Content: "zircon alpha project memo",
	}); err != nil {
		t.Fatalf("CreateRecord ALPHA: %v", err)
	}
	if _, err := st.CreateRecord(ctx, trAlice, model.GlobalProjectKey, pg.CreateRecordInput{
		Name: "global-rec.md", Kind: "note", Title: "Global Zircon", Content: "zircon global shared memo",
	}); err != nil {
		t.Fatalf("CreateRecord GLOBAL: %v", err)
	}
	personalRes, err := st.CreateRecord(ctx, trAlice, "personal", pg.CreateRecordInput{
		Name: "alice-rec.md", Kind: "note", Title: "Personal Zircon", Content: "zircon personal private memo",
	})
	if err != nil {
		t.Fatalf("CreateRecord personal: %v", err)
	}
	personalKey := personalRes.Record.Project

	worker := ingest.NewWorker(ingest.WorkerConfig{
		Pool:   st.Pool(),
		Logger: logger,
	})
	drainWorker(t, ctx, worker)

	eng := NewEngine(EngineConfig{
		Pool:            st.Pool(),
		CutoffThreshold: 0.99,
		Logger:          logger,
	})

	hasProject := func(items []pg.ContextItem, key string) bool {
		for _, it := range items {
			if it.Project == key {
				return true
			}
		}
		return false
	}

	// 1. -p ALPHA excludes personal by default.
	res, err := eng.Query(ctx, pg.ContextQueryRequest{
		Query: "zircon", Project: "ALPHA", MaxResults: 10,
	})
	if err != nil {
		t.Fatalf("Query ALPHA: %v", err)
	}
	if hasProject(res.Items, personalKey) {
		t.Errorf("-p ALPHA leaked personal item: %+v", res.Items)
	}
	if !hasProject(res.Items, "ALPHA") {
		t.Errorf("-p ALPHA missing ALPHA item: %+v", res.Items)
	}

	// 2. Unscoped query excludes personal by default.
	res, err = eng.Query(ctx, pg.ContextQueryRequest{
		Query: "zircon", MaxResults: 10,
	})
	if err != nil {
		t.Fatalf("Query unscoped: %v", err)
	}
	if hasProject(res.Items, personalKey) {
		t.Errorf("unscoped query leaked personal item: %+v", res.Items)
	}

	// 3. Unscoped query with include_personal=true + explicit alice includes personal.
	res, err = eng.Query(ctx, pg.ContextQueryRequest{
		Query: "zircon", IncludePersonal: boolPtr(true), UserID: "alice", UserIDExplicit: true, MaxResults: 10,
	})
	if err != nil {
		t.Fatalf("Query unscoped include_personal: %v", err)
	}
	if !hasProject(res.Items, personalKey) {
		t.Errorf("unscoped include_personal missing personal item: %+v", res.Items)
	}

	// 4. -p personal --user alice excludes GLOBAL by default.
	res, err = eng.Query(ctx, pg.ContextQueryRequest{
		Query: "zircon", Project: "personal", UserID: "alice", UserIDExplicit: true, MaxResults: 10,
	})
	if err != nil {
		t.Fatalf("Query personal: %v", err)
	}
	if !hasProject(res.Items, personalKey) {
		t.Errorf("-p personal missing personal item: %+v", res.Items)
	}
	if hasProject(res.Items, model.GlobalProjectKey) || hasProject(res.Items, "ALPHA") {
		t.Errorf("-p personal leaked GLOBAL or ALPHA by default: %+v", res.Items)
	}

	// 5. -p personal --user alice with include_global=true includes GLOBAL.
	res, err = eng.Query(ctx, pg.ContextQueryRequest{
		Query: "zircon", Project: "personal", IncludeGlobal: boolPtr(true), UserID: "alice", UserIDExplicit: true, MaxResults: 10,
	})
	if err != nil {
		t.Fatalf("Query personal include_global=true: %v", err)
	}
	if !hasProject(res.Items, personalKey) || !hasProject(res.Items, model.GlobalProjectKey) {
		t.Errorf("-p personal include_global=true expected personal+GLOBAL, got: %+v", res.Items)
	}

	// 6. -p personal for user without personal scope returns empty cleanly without error/mutation.
	var projBefore int
	_ = st.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM project`).Scan(&projBefore)
	res, err = eng.Query(ctx, pg.ContextQueryRequest{
		Query: "zircon", Project: "personal", UserID: "bob", UserIDExplicit: true, MaxResults: 10,
	})
	if err != nil {
		t.Fatalf("Query personal for bob: %v", err)
	}
	if len(res.Items) != 0 {
		t.Errorf("expected 0 items for bob, got %d", len(res.Items))
	}
	var projAfter int
	_ = st.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM project`).Scan(&projAfter)
	if projAfter != projBefore {
		t.Errorf("Query personal mutated project count: before=%d after=%d", projBefore, projAfter)
	}

	// 7. Missing explicit user fails with ValidationError.
	_, err = eng.Query(ctx, pg.ContextQueryRequest{
		Query: "zircon", Project: "personal", UserID: "alice", UserIDExplicit: false,
	})
	var verr *model.ValidationError
	if !errors.As(err, &verr) {
		t.Errorf("expected ValidationError without explicit user, got %v", err)
	}
}
