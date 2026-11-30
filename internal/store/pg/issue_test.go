package pg

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
)

func TestUpdateIssueAgentTemplateWithSingleConnection(t *testing.T) {
	ctx := t.Context()
	dsn := createIsolatedTestDB(t, testPGDSN(t))
	st, err := Open(ctx, dsn, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.EnsureActors(ctx, []model.Actor{
		{ID: trOwner.Actor, Kind: model.ActorUser},
		{ID: trWorker.Actor, Kind: model.ActorAgent},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(ctx, trOwner, CreateProjectInput{Key: "APP", Name: "Test project"}); err != nil {
		t.Fatal(err)
	}
	created, err := st.CreateIssue(ctx, trOwner, "APP", CreateIssueInput{Title: "An issue", Type: model.TypeFeature})
	if err != nil {
		t.Fatal(err)
	}

	updateCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	bug := model.TypeBug
	invalidBody := "A description without the bug template"
	_, err = st.UpdateIssue(updateCtx, trWorker, created.Issue.Key, &created.Issue.Version, IssuePatch{Type: &bug, Body: &invalidBody})
	var validation *model.ValidationError
	if !errors.As(err, &validation) || len(validation.Fields) != 1 || validation.Fields[0].Field != "body" {
		t.Fatalf("invalid template update: %v, want body validation error", err)
	}

	template, ok := model.TemplateFor(bug)
	if !ok {
		t.Fatal("bug template missing")
	}
	updated, err := st.UpdateIssue(updateCtx, trWorker, created.Issue.Key, &created.Issue.Version, IssuePatch{Type: &bug, Body: &template.Body})
	if err != nil || updated.Issue.Type != bug || updated.Issue.Body != template.Body {
		t.Fatalf("update with valid bug template = %+v, err = %v", updated.Issue, err)
	}
}
