package pg

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wsk0715/agent-board/internal/model"
	"github.com/wsk0715/agent-board/internal/store"
)

func TestMigration0007PreservesAllExistingDataVerbatim(t *testing.T) {
	baseDSN := testPGDSN(t)
	dsn := createIsolatedTestDB(t, baseDSN)
	ctx := context.Background()

	applyMigrationsUpTo(t, ctx, dsn, []string{
		"0001_init.sql",
		"0002_activity_body_raw.sql",
		"0003_session_attribution_and_actor_registry.sql",
		"0004_work_span_and_git_attribution.sql",
		"0005_web_auth.sql",
		"0006_sync_archived_rag_chunks.sql",
	})

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect seed pool: %v", err)
	}

	// Seed representative rows in all 9 tracked tables on pre-0007 schema.
	seedSQL := `
INSERT INTO actor (id, kind, active) VALUES ('owner', 'user', TRUE) ON CONFLICT (id) DO NOTHING;
INSERT INTO actor (id, kind, active) VALUES ('agent1', 'agent', TRUE) ON CONFLICT (id) DO NOTHING;

INSERT INTO project (key, name, scope_kind, status, next_number, created_by, updated_by)
VALUES ('DEMO', 'Demo Project', 'project', 'active', 2, 'owner', 'owner');

INSERT INTO issue (project_id, number, key, title, body, type, status, priority, status_changed_by, created_by, updated_by)
SELECT id, 1, 'DEMO-1', 'Existing Issue', 'Issue body verbatim', 'feature', 'backlog', 'P1', 'owner', 'owner', 'owner'
FROM project WHERE key = 'DEMO';

INSERT INTO spec_document (project_id, slug, kind, title, tags, archived, created_by, updated_by)
SELECT id, 'existing-spec', 'design', 'Existing Spec', '["core"]'::jsonb, FALSE, 'owner', 'owner'
FROM project WHERE key = 'DEMO';

INSERT INTO spec_revision (spec_document_id, revision_no, title, content, sha256, size_bytes, change_summary, created_by, session_id, client_host)
SELECT id, 1, 'Existing Spec', '# Spec body verbatim', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 20, 'initial', 'owner', 'sess-1', 'host-1'
FROM spec_document WHERE slug = 'existing-spec';

UPDATE spec_document
SET current_revision_id = (SELECT id FROM spec_revision WHERE revision_no = 1 LIMIT 1)
WHERE slug = 'existing-spec';

INSERT INTO record_document (project_id, name, kind, title, tags, archived, imported, sha256, size_bytes, content, created_by, updated_by)
SELECT id, 'existing-record.md', 'decision', 'Existing Record', '["v1"]'::jsonb, FALSE, FALSE, 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', 22, '# Record body verbatim', 'owner', 'owner'
FROM project WHERE key = 'DEMO';

INSERT INTO resource_activity (project_id, resource, resource_id, kind, actor_id, session_id, client_host, changes)
SELECT id, 'project', id, 'created', 'owner', 'sess-1', 'host-1', '{"key":{"to":"DEMO"}}'::jsonb
FROM project WHERE key = 'DEMO';

INSERT INTO message (project_id, created_by, created_session, created_host, title, body, expires_at)
SELECT id, 'owner', 'sess-1', 'host-1', 'Existing Message', 'Message body verbatim', now() + interval '1 day'
FROM project WHERE key = 'DEMO';

INSERT INTO rag_chunk (project_id, source_type, source_id, chunk_index, section_path, header_prefix, chunk_text, search_text, content_sha256, archived)
SELECT p.id, 'record', r.id, 0, '', '', 'Record body verbatim', 'Record body verbatim', r.sha256, FALSE
FROM project p JOIN record_document r ON r.project_id = p.id WHERE p.key = 'DEMO';

INSERT INTO graph_edge (project_id, source_type, source_id, target_type, target_id, kind, origin, status, created_by)
SELECT p.id, 'record', r.id, 'issue', i.id, 'about', 'explicit', 'confirmed', 'owner'
FROM project p
JOIN record_document r ON r.project_id = p.id
JOIN issue i ON i.project_id = p.id
WHERE p.key = 'DEMO';
`
	if _, err := pool.Exec(ctx, seedSQL); err != nil {
		pool.Close()
		t.Fatalf("seed pre-0007 data: %v", err)
	}

	type tableSnapshot struct {
		count int
		rows  string
	}
	tables := []struct {
		name  string
		query string
	}{
		{"project", `SELECT COALESCE(json_agg(t ORDER BY id)::text, '[]') FROM (SELECT id, key, name, scope_kind, status, next_number, created_at, updated_at, created_by, updated_by, created_session_id, updated_session_id FROM project) t`},
		{"record_document", `SELECT COALESCE(json_agg(t ORDER BY id)::text, '[]') FROM record_document t`},
		{"spec_document", `SELECT COALESCE(json_agg(t ORDER BY id)::text, '[]') FROM spec_document t`},
		{"spec_revision", `SELECT COALESCE(json_agg(t ORDER BY id)::text, '[]') FROM spec_revision t`},
		{"issue", `SELECT COALESCE(json_agg(t ORDER BY id)::text, '[]') FROM issue t`},
		{"resource_activity", `SELECT COALESCE(json_agg(t ORDER BY id)::text, '[]') FROM resource_activity t`},
		{"message", `SELECT COALESCE(json_agg(t ORDER BY id)::text, '[]') FROM message t`},
		{"rag_chunk", `SELECT COALESCE(json_agg(t ORDER BY id)::text, '[]') FROM rag_chunk t`},
		{"graph_edge", `SELECT COALESCE(json_agg(t ORDER BY id)::text, '[]') FROM graph_edge t`},
	}

	takeSnapshots := func(p *pgxpool.Pool) map[string]tableSnapshot {
		out := make(map[string]tableSnapshot, len(tables))
		for _, tbl := range tables {
			var snap tableSnapshot
			if err := p.QueryRow(ctx, `SELECT COUNT(*) FROM `+tbl.name).Scan(&snap.count); err != nil {
				t.Fatalf("count %s: %v", tbl.name, err)
			}
			if err := p.QueryRow(ctx, tbl.query).Scan(&snap.rows); err != nil {
				t.Fatalf("snapshot %s: %v", tbl.name, err)
			}
			if snap.count == 0 {
				t.Fatalf("expected non-empty seed for table %s", tbl.name)
			}
			out[tbl.name] = snap
		}
		return out
	}

	before := takeSnapshots(pool)
	pool.Close()

	// Run real migration runner (applies 0007_personal_scope.sql).
	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("Open (apply 0007): %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var migName string
	if err := st.Pool().QueryRow(ctx, `SELECT name FROM schema_migrations WHERE version = 7`).Scan(&migName); err != nil {
		t.Fatalf("schema_migrations version 7: %v", err)
	}
	if migName != "0007_personal_scope.sql" {
		t.Fatalf("version 7 name = %q, want 0007_personal_scope.sql", migName)
	}

	after := takeSnapshots(st.Pool())
	for _, tbl := range tables {
		b := before[tbl.name]
		a := after[tbl.name]
		if a.count != b.count {
			t.Errorf("table %s row count changed: before=%d after=%d", tbl.name, b.count, a.count)
		}
		if a.rows != b.rows {
			t.Errorf("table %s rows modified by 0007 migration!\nbefore: %s\nafter:  %s", tbl.name, b.rows, a.rows)
		}
	}

	// Verify all pre-existing project rows have owner_user_id IS NULL.
	var nonNullOwners int
	if err := st.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM project WHERE owner_user_id IS NOT NULL`).Scan(&nonNullOwners); err != nil {
		t.Fatalf("check owner_user_id: %v", err)
	}
	if nonNullOwners != 0 {
		t.Errorf("pre-existing projects have %d non-null owner_user_id rows, want 0", nonNullOwners)
	}
}

func TestPersonalScopeRecordSpecAndIsolation(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	trNoExplicit := Trace{Actor: "agent1", SessionID: "s-1", ClientHost: "h-1", UserID: "alice", UserIDExplicit: false}
	trAlice := Trace{Actor: "agent1", SessionID: "s-1", ClientHost: "h-1", UserID: "alice", UserIDExplicit: true}
	ctxAlice := model.WithTrace(ctx, trAlice)

	// 1. Missing explicit user must fail validation on personal scope.
	if _, err := st.CreateRecord(ctx, trNoExplicit, "personal", CreateRecordInput{
		Name: "note.md", Kind: "note", Title: "Note", Content: "hello",
	}); err == nil {
		t.Fatalf("expected validation error when UserIDExplicit=false")
	} else {
		var verr *model.ValidationError
		if !errors.As(err, &verr) {
			t.Fatalf("expected *model.ValidationError, got %T: %v", err, err)
		}
	}

	// 2. Read before creation returns ErrNotFound without mutating project table.
	var projBefore int
	_ = st.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM project`).Scan(&projBefore)
	if _, err := st.GetRecord(ctxAlice, "personal", "missing.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetRecord before creation = %v, want ErrNotFound", err)
	}
	if _, _, err := st.ListRecords(ctxAlice, "personal", RecordFilter{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ListRecords before creation = %v, want ErrNotFound", err)
	}
	if _, err := st.GetSpec(ctxAlice, "personal", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetSpec before creation = %v, want ErrNotFound", err)
	}
	var projAfterRead int
	_ = st.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM project`).Scan(&projAfterRead)
	if projAfterRead != projBefore {
		t.Fatalf("read mutated project count: before=%d after=%d", projBefore, projAfterRead)
	}

	// 3. Create record & spec under personal scope auto-creates personal project idempotently.
	recRes, err := st.CreateRecord(ctx, trAlice, "personal", CreateRecordInput{
		Name: "alice-note.md", Kind: "note", Title: "Alice Note", Content: "Personal secret note for alice",
	})
	if err != nil {
		t.Fatalf("CreateRecord personal: %v", err)
	}
	wantKey := model.PersonalProjectKeyForUser("alice")
	if recRes.Record.Project != wantKey {
		t.Fatalf("record.Project = %q, want %q", recRes.Record.Project, wantKey)
	}
	gotRec, err := st.GetRecord(ctxAlice, "personal", "alice-note.md")
	if err != nil || gotRec.Title != "Alice Note" {
		t.Fatalf("GetRecord personal = (%+v, %v)", gotRec, err)
	}
	recs, total, err := st.ListRecords(ctxAlice, "personal", RecordFilter{})
	if err != nil || total != 1 || len(recs) != 1 {
		t.Fatalf("ListRecords personal = (%d, %d, %v)", len(recs), total, err)
	}

	specRes, err := st.UpsertSpec(ctx, trAlice, "personal", "alice-spec", UpsertSpecInput{
		Title: "Alice Spec", Kind: "design", Content: "# Personal Spec", ChangeSummary: "v1",
	})
	if err != nil {
		t.Fatalf("UpsertSpec personal: %v", err)
	}
	if specRes.Spec.Project != wantKey {
		t.Fatalf("spec.Project = %q, want %q", specRes.Spec.Project, wantKey)
	}
	gotSpec, err := st.GetSpec(ctxAlice, "personal", "alice-spec")
	if err != nil || gotSpec.Title != "Alice Spec" {
		t.Fatalf("GetSpec personal = (%+v, %v)", gotSpec, err)
	}
	specs, specTotal, err := st.ListSpecs(ctxAlice, "personal", SpecFilter{})
	if err != nil || specTotal != 1 || len(specs) != 1 {
		t.Fatalf("ListSpecs personal = (%d, %d, %v)", len(specs), specTotal, err)
	}

	// 4. Create regular project and verify views exclude personal scope.
	if _, err := st.CreateProject(ctx, trAlice, CreateProjectInput{Key: "ALPHA", Name: "Alpha"}); err != nil {
		t.Fatalf("CreateProject ALPHA: %v", err)
	}
	projs, pTotal, err := st.CompatListProjects(ctx, []model.ProjectStatus{model.ProjectActive}, nil, 50, 0)
	if err != nil {
		t.Fatalf("CompatListProjects: %v", err)
	}
	if pTotal != 1 || len(projs) != 1 || projs[0].Key != "ALPHA" {
		t.Fatalf("CompatListProjects leaked personal/global: total=%d items=%+v", pTotal, projs)
	}
	agenda, err := st.CompatAgenda(ctx, nil, 10)
	if err != nil {
		t.Fatalf("CompatAgenda: %v", err)
	}
	for _, ap := range agenda.Projects {
		if ap.Project.ScopeKind != model.ScopeProject {
			t.Errorf("CompatAgenda included non-project scope: %+v", ap.Project)
		}
	}
	digest, err := st.CompatDigest(ctx, nil, time.Now().Add(-time.Hour), nil, 10)
	if err != nil {
		t.Fatalf("CompatDigest: %v", err)
	}
	for _, dp := range digest.Projects {
		if dp.Project.ScopeKind != model.ScopeProject {
			t.Errorf("CompatDigest included non-project scope: %+v", dp.Project)
		}
	}

	// 5. Unscoped CompatSearchDocuments & CompatSearch exclude personal documents by default.
	docs, docTotal, err := st.CompatSearchDocuments(ctx, store.DocumentFilter{Limit: 50})
	if err != nil {
		t.Fatalf("CompatSearchDocuments unscoped: %v", err)
	}
	if docTotal != 0 || len(docs) != 0 {
		t.Errorf("CompatSearchDocuments unscoped leaked personal docs: total=%d", docTotal)
	}
	hits, hitTotal, err := st.CompatSearch(ctx, store.SearchFilter{Query: "Personal secret", Limit: 50})
	if err != nil {
		t.Fatalf("CompatSearch unscoped: %v", err)
	}
	if hitTotal != 0 || len(hits) != 0 {
		t.Errorf("CompatSearch unscoped leaked personal hits: total=%d", hitTotal)
	}

	// 6. Project-only writes rejected with ErrProjectScopeRequired on personal alias, internal key, and GLOBAL.
	featureBody := "## 배경\n테스트\n\n## 할 일\n테스트\n\n## 완료 조건\n테스트\n"
	for _, target := range []string{"personal", wantKey, model.GlobalProjectKey} {
		if _, err := st.CreateIssue(ctx, trAlice, target, CreateIssueInput{
			Title: "Nope", Body: featureBody, Type: model.TypeFeature, Priority: model.P2,
		}); !errors.Is(err, ErrProjectScopeRequired) {
			t.Errorf("CreateIssue(%q) = %v, want ErrProjectScopeRequired", target, err)
		}
		if _, err := st.CreateEpic(ctx, trAlice, target, CreateEpicInput{Title: "Nope"}); !errors.Is(err, ErrProjectScopeRequired) {
			t.Errorf("CreateEpic(%q) = %v, want ErrProjectScopeRequired", target, err)
		}
		if _, err := st.CreateMilestone(ctx, trAlice, target, CreateMilestoneInput{Name: "Nope"}); !errors.Is(err, ErrProjectScopeRequired) {
			t.Errorf("CreateMilestone(%q) = %v, want ErrProjectScopeRequired", target, err)
		}
		if _, err := st.CreateMessage(ctx, trAlice, target, CreateMessageInput{Title: "Nope", Body: "hi"}); !errors.Is(err, ErrProjectScopeRequired) {
			t.Errorf("CreateMessage(%q) = %v, want ErrProjectScopeRequired", target, err)
		}
	}

	// 7. Direct project management mutations on personal scope rejected with ErrPersonalScopeProtected.
	if _, err := st.CreateProject(ctx, trAlice, CreateProjectInput{Key: "personal", Name: "Nope"}); !errors.Is(err, ErrPersonalScopeProtected) {
		t.Errorf("CreateProject(personal) = %v, want ErrPersonalScopeProtected", err)
	}
	newName := "Renamed"
	if _, err := st.UpdateProject(ctx, trAlice, "personal", ProjectPatch{Name: &newName}); !errors.Is(err, ErrPersonalScopeProtected) {
		t.Errorf("UpdateProject(personal) = %v, want ErrPersonalScopeProtected", err)
	}
	if _, err := st.UpdateProject(ctx, trAlice, wantKey, ProjectPatch{Name: &newName}); !errors.Is(err, ErrPersonalScopeProtected) {
		t.Errorf("UpdateProject(%q) = %v, want ErrPersonalScopeProtected", wantKey, err)
	}
	if _, err := st.DeleteProject(ctx, trAlice, wantKey); !errors.Is(err, ErrPersonalScopeProtected) {
		t.Errorf("DeleteProject(%q) = %v, want ErrPersonalScopeProtected", wantKey, err)
	}
}
