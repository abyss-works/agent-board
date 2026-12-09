package pg

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/wsk0715/agent-board/internal/model"
)

func TestMigration0006SyncArchivedRagChunksEmbedded(t *testing.T) {
	body, err := migrationFS.ReadFile("migrations/0006_sync_archived_rag_chunks.sql")
	if err != nil {
		t.Fatalf("read 0006_sync_archived_rag_chunks.sql from embedded FS: %v", err)
	}
	sqlText := string(body)
	for _, want := range []string{
		"UPDATE rag_chunk",
		"FROM record_document",
		"source_type = 'record'",
		"archived",
	} {
		if !strings.Contains(sqlText, want) {
			t.Errorf("0006_sync_archived_rag_chunks.sql missing %q", want)
		}
	}
}

func TestFormatSupersededByRef(t *testing.T) {
	cases := []struct {
		name      string
		nodeType  string
		srcProj   string
		srcName   string
		targetPrj string
		want      string
	}{
		{"same project record", "record", "DEMO", "2026-10-05-1000-decision-v2.md", "DEMO", "2026-10-05-1000-decision-v2.md"},
		{"cross project record", "record", "OTHER", "2026-10-05-1000-decision-v2.md", "DEMO", "OTHER/2026-10-05-1000-decision-v2.md"},
		{"same project spec", "spec", "DEMO", "auth-architecture", "DEMO", "spec:auth-architecture"},
		{"cross project spec", "spec", "OTHER", "auth-architecture", "DEMO", "spec:OTHER/auth-architecture"},
		{"issue node", "issue", "DEMO", "DEMO-42", "DEMO", "issue:DEMO-42"},
		{"epic node", "epic", "DEMO", "E-1", "DEMO", "epic:E-1"},
		{"empty name returns empty", "record", "DEMO", "", "DEMO", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatSupersededByRef(tc.nodeType, tc.srcProj, tc.srcName, tc.targetPrj)
			if got != tc.want {
				t.Errorf("formatSupersededByRef(%q, %q, %q, %q) = %q, want %q",
					tc.nodeType, tc.srcProj, tc.srcName, tc.targetPrj, got, tc.want)
			}
		})
	}
}

func TestExtractFrontmatterRelationRefs(t *testing.T) {
	t.Run("plain markdown without frontmatter", func(t *testing.T) {
		refs := extractFrontmatterRelationRefs("# Plain Title\n\nNo frontmatter here.\n")
		if len(refs) != 0 {
			t.Fatalf("expected 0 refs, got %+v", refs)
		}
	})

	t.Run("parses supersedes related issue issues and skips placeholders/duplicates", func(t *testing.T) {
		content := `---
kind: decision
title: Auth policy v2
supersedes: [2026-10-01-1000-decision-v1.md, "<placeholder>", 2026-10-01-1000-decision-v1.md]
related: 2026-10-02-1000-report-notes.md
issue: demo-1
issues: [DEMO-1, DEMO-2]
---
# Auth policy v2
`
		got := extractFrontmatterRelationRefs(content)
		want := []frontmatterRelationRef{
			{kind: model.RelSupersedes, target: "2026-10-01-1000-decision-v1.md"},
			{kind: model.RelRelated, target: "2026-10-02-1000-report-notes.md"},
			{kind: model.RelAbout, target: "DEMO-1"},
			{kind: model.RelAbout, target: "DEMO-2"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("extractFrontmatterRelationRefs = %+v, want %+v", got, want)
		}
	})
}

func TestCompatSetDocumentArchivedSyncsRagChunk(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	proj, err := st.CreateProject(ctx, trOwner, CreateProjectInput{Key: "ARC", Name: "Archive Sync"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	rec, err := st.CreateRecord(ctx, trOwner, proj.Key, CreateRecordInput{
		Name:    "2026-10-01-1000-decision-alpha.md",
		Kind:    "decision",
		Title:   "Alpha",
		Content: "# Alpha\nBody text.",
	})
	if err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}
	if _, err := st.Pool().Exec(ctx, `
		INSERT INTO rag_chunk (project_id, source_type, source_id, chunk_index, chunk_text, search_text, content_sha256, archived)
		VALUES ($1, 'record', $2, 0, 'Body text.', 'Body text.', $3, false)`,
		proj.ID, rec.Record.ID, rec.Record.SHA256,
	); err != nil {
		t.Fatalf("seed rag_chunk: %v", err)
	}

	if _, err := st.CompatSetDocumentArchived(ctx, trOwner, proj.Key, rec.Record.Name, true); err != nil {
		t.Fatalf("CompatSetDocumentArchived(true): %v", err)
	}
	var chunkArchived bool
	if err := st.Pool().QueryRow(ctx, `SELECT archived FROM rag_chunk WHERE source_type = 'record' AND source_id = $1`, rec.Record.ID).Scan(&chunkArchived); err != nil {
		t.Fatalf("query rag_chunk archived: %v", err)
	}
	if !chunkArchived {
		t.Fatalf("expected rag_chunk.archived=true after CompatSetDocumentArchived(true)")
	}

	if _, err := st.CompatSetDocumentArchived(ctx, trOwner, proj.Key, rec.Record.Name, false); err != nil {
		t.Fatalf("CompatSetDocumentArchived(false): %v", err)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT archived FROM rag_chunk WHERE source_type = 'record' AND source_id = $1`, rec.Record.ID).Scan(&chunkArchived); err != nil {
		t.Fatalf("query rag_chunk archived after unarchive: %v", err)
	}
	if chunkArchived {
		t.Fatalf("expected rag_chunk.archived=false after CompatSetDocumentArchived(false)")
	}
}

func TestCompatGetDocumentMultiHopAndSpecSupersededBy(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	proj, err := st.CreateProject(ctx, trOwner, CreateProjectInput{Key: "SUP", Name: "Supersedes Chain"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	recA, err := st.CreateRecord(ctx, trOwner, proj.Key, CreateRecordInput{
		Name: "2026-10-01-1000-decision-a.md", Kind: "decision", Title: "A", Content: "# A\n",
	})
	if err != nil {
		t.Fatalf("CreateRecord A: %v", err)
	}
	recB, err := st.CreateRecord(ctx, trOwner, proj.Key, CreateRecordInput{
		Name: "2026-10-02-1000-decision-b.md", Kind: "decision", Title: "B",
		Content: "---\nsupersedes: 2026-10-01-1000-decision-a.md\n---\n# B\n",
	})
	if err != nil {
		t.Fatalf("CreateRecord B: %v", err)
	}
	recC, err := st.CreateRecord(ctx, trOwner, proj.Key, CreateRecordInput{
		Name: "2026-10-03-1000-decision-c.md", Kind: "decision", Title: "C",
		Content: "---\nsupersedes: 2026-10-02-1000-decision-b.md\n---\n# C\n",
	})
	if err != nil {
		t.Fatalf("CreateRecord C: %v", err)
	}

	gotA, err := st.CompatGetDocument(ctx, proj.Key, recA.Record.Name)
	if err != nil {
		t.Fatalf("CompatGetDocument A: %v", err)
	}
	if gotA.State != model.StateSuperseded || !reflect.DeepEqual(gotA.SupersededBy, []string{recC.Record.Name}) {
		t.Fatalf("A: state=%s superseded_by=%v, want superseded [%s]", gotA.State, gotA.SupersededBy, recC.Record.Name)
	}

	// Now supersede C with a spec document.
	spec, err := st.UpsertSpec(ctx, trOwner, proj.Key, "canonical-policy", UpsertSpecInput{
		Kind: "spec", Title: "Canonical Policy", Content: "# Canonical\n",
	})
	if err != nil {
		t.Fatalf("UpsertSpec: %v", err)
	}
	if _, err := st.Pool().Exec(ctx, `
		INSERT INTO graph_edge (project_id, source_type, source_id, target_type, target_id, kind, origin, status, created_by)
		VALUES ($1, 'spec', $2, 'record', $3, 'supersedes', 'explicit', 'confirmed', 'owner')`,
		proj.ID, spec.Spec.ID, recC.Record.ID,
	); err != nil {
		t.Fatalf("insert spec supersedes edge: %v", err)
	}

	gotAAfterSpec, err := st.CompatGetDocument(ctx, proj.Key, recA.Record.Name)
	if err != nil {
		t.Fatalf("CompatGetDocument A after spec: %v", err)
	}
	if gotAAfterSpec.State != model.StateSuperseded || !reflect.DeepEqual(gotAAfterSpec.SupersededBy, []string{"spec:canonical-policy"}) {
		t.Fatalf("A after spec: state=%s superseded_by=%v, want superseded [spec:canonical-policy]", gotAAfterSpec.State, gotAAfterSpec.SupersededBy)
	}
	gotB, err := st.CompatGetDocument(ctx, proj.Key, recB.Record.Name)
	if err != nil {
		t.Fatalf("CompatGetDocument B after spec: %v", err)
	}
	if !reflect.DeepEqual(gotB.SupersededBy, []string{"spec:canonical-policy"}) {
		t.Fatalf("B after spec: superseded_by=%v, want [spec:canonical-policy]", gotB.SupersededBy)
	}
}

func TestCreateRecordParsesFrontmatterEdges(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	proj, err := st.CreateProject(ctx, trOwner, CreateProjectInput{Key: "FME", Name: "Frontmatter Edges"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	iss, err := st.CreateIssue(ctx, trOwner, proj.Key, CreateIssueInput{Title: "Track policy", Type: model.TypeFeature, Priority: model.P2})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	oldRec, err := st.CreateRecord(ctx, trOwner, proj.Key, CreateRecordInput{
		Name: "2026-10-01-1000-decision-old.md", Kind: "decision", Title: "Old", Content: "# Old\nPlain markdown.",
	})
	if err != nil {
		t.Fatalf("CreateRecord old: %v", err)
	}
	relRec, err := st.CreateRecord(ctx, trOwner, proj.Key, CreateRecordInput{
		Name: "2026-10-01-1100-report-bg.md", Kind: "report", Title: "BG", Content: "# Background\n",
	})
	if err != nil {
		t.Fatalf("CreateRecord bg: %v", err)
	}

	newContent := "---\nkind: decision\nsupersedes: [" + oldRec.Record.Name + ", missing-doc.md]\nrelated: " + relRec.Record.Name + "\nissues: [" + iss.Issue.Key + ", FME-9999]\n---\n# New Decision\n"
	newRec, err := st.CreateRecord(ctx, trOwner, proj.Key, CreateRecordInput{
		Name: "2026-10-02-1000-decision-new.md", Kind: "decision", Title: "New", Content: newContent,
	})
	if err != nil {
		t.Fatalf("CreateRecord new: %v", err)
	}

	got, err := st.CompatGetDocument(ctx, proj.Key, newRec.Record.Name)
	if err != nil {
		t.Fatalf("CompatGetDocument new: %v", err)
	}
	if !reflect.DeepEqual(got.Supersedes, []string{oldRec.Record.Name}) {
		t.Errorf("supersedes = %v, want [%s]", got.Supersedes, oldRec.Record.Name)
	}
	if !reflect.DeepEqual(got.Related, []string{relRec.Record.Name}) {
		t.Errorf("related = %v, want [%s]", got.Related, relRec.Record.Name)
	}
	if !reflect.DeepEqual(got.Issues, []string{iss.Issue.Key}) {
		t.Errorf("issues = %v, want [%s]", got.Issues, iss.Issue.Key)
	}
}
