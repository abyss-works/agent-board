package pg

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func assertPGCode(t *testing.T, err error, wantCode string, desc string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected PG error %s, got nil", desc, wantCode)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("%s: expected *pgconn.PgError (%s), got %T: %v", desc, wantCode, err, err)
	}
	if pgErr.Code != wantCode {
		t.Fatalf("%s: PG error code = %s (%s), want %s", desc, pgErr.Code, pgErr.Message, wantCode)
	}
}

func TestMigration0004FreshEmptyDBAndIdempotent(t *testing.T) {
	baseDSN := testPGDSN(t)
	dsn := createIsolatedTestDB(t, baseDSN)
	ctx := context.Background()

	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("Open fresh DB: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var migName string
	if err := st.Pool().QueryRow(ctx, `SELECT name FROM schema_migrations WHERE version = 4`).Scan(&migName); err != nil {
		t.Fatalf("migration version 4 not recorded: %v", err)
	}
	if migName != "0004_work_span_and_git_attribution.sql" {
		t.Fatalf("migration 4 name = %q, want 0004_work_span_and_git_attribution.sql", migName)
	}

	wantTables := []string{"work_span", "work_span_git_range", "work_span_git_commit"}
	for _, tbl := range wantTables {
		var exists bool
		if err := st.Pool().QueryRow(ctx,
			`SELECT EXISTS (
				SELECT 1 FROM information_schema.tables
				WHERE table_schema = 'public' AND table_name = $1
			)`, tbl,
		).Scan(&exists); err != nil {
			t.Fatalf("check table %s: %v", tbl, err)
		}
		if !exists {
			t.Errorf("missing expected table %s", tbl)
		}
	}

	wantIndexes := []string{
		"idx_work_span_open_session",
		"idx_work_span_issue",
		"idx_work_span_session",
		"idx_work_span_claim",
		"idx_work_span_git_range_span",
		"idx_work_span_git_range_repo",
		"idx_work_span_git_range_integration_sha",
		"idx_work_span_git_commit_range",
		"idx_work_span_git_commit_sha_prefix",
	}
	for _, idx := range wantIndexes {
		var exists bool
		if err := st.Pool().QueryRow(ctx,
			`SELECT EXISTS (
				SELECT 1 FROM pg_indexes
				WHERE schemaname = 'public' AND indexname = $1
			)`, idx,
		).Scan(&exists); err != nil {
			t.Fatalf("check index %s: %v", idx, err)
		}
		if !exists {
			t.Errorf("missing expected index %s", idx)
		}
	}

	// Re-open the migrated DB to confirm idempotency.
	st2, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("re-open migrated DB: %v", err)
	}
	_ = st2.Close()
}

func TestMigration0004UpgradeFrom0003(t *testing.T) {
	baseDSN := testPGDSN(t)
	dsn := createIsolatedTestDB(t, baseDSN)
	ctx := context.Background()

	applyMigrationsUpTo(t, ctx, dsn, []string{
		"0001_init.sql",
		"0002_activity_body_raw.sql",
		"0003_session_attribution_and_actor_registry.sql",
	})

	// Seed pre-0004 project, issue, and session rows.
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect pre-0004 pool: %v", err)
	}
	var projID, issueID, sessPK int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO project (key, name, created_by, updated_by) VALUES ('PROJ', 'Project', 'system', 'system') RETURNING id`,
	).Scan(&projID); err != nil {
		pool.Close()
		t.Fatalf("seed project: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO issue (project_id, number, key, title, type, status, priority, created_by, updated_by, status_changed_by)
		 VALUES ($1, 1, 'PROJ-1', 'Existing issue', 'feature', 'doing', 'P2', 'system', 'system', 'system')
		 RETURNING id`,
		projID,
	).Scan(&issueID); err != nil {
		pool.Close()
		t.Fatalf("seed issue: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO session (actor_id, session_id, last_host) VALUES ('claude', 'sess-pre-0004', 'devbox') RETURNING id`,
	).Scan(&sessPK); err != nil {
		pool.Close()
		t.Fatalf("seed session: %v", err)
	}
	pool.Close()

	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("Open upgrade to 0004: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Existing issue stays intact and accepts a new work_span row.
	var title string
	if err := st.Pool().QueryRow(ctx, `SELECT title FROM issue WHERE id = $1`, issueID).Scan(&title); err != nil {
		t.Fatalf("read existing issue: %v", err)
	}
	if title != "Existing issue" {
		t.Fatalf("existing issue title = %q, want Existing issue", title)
	}

	var spanID int64
	if err := st.Pool().QueryRow(ctx,
		`INSERT INTO work_span (issue_id, session_pk, actor_id, session_id, client_host, model)
		 VALUES ($1, $2, 'claude', 'sess-pre-0004', 'devbox', 'claude-sonnet-4-5')
		 RETURNING id`,
		issueID, sessPK,
	).Scan(&spanID); err != nil {
		t.Fatalf("insert work_span after upgrade: %v", err)
	}
	if spanID <= 0 {
		t.Fatalf("spanID = %d, want > 0", spanID)
	}
}

func TestMigration0004ConstraintsAndPrefixLookup(t *testing.T) {
	baseDSN := testPGDSN(t)
	dsn := createIsolatedTestDB(t, baseDSN)
	ctx := context.Background()

	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var projID, issueID, sess1PK, sess2PK int64
	if err := st.Pool().QueryRow(ctx,
		`INSERT INTO project (key, name, created_by, updated_by) VALUES ('PROJ', 'Project', 'system', 'system') RETURNING id`,
	).Scan(&projID); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if err := st.Pool().QueryRow(ctx,
		`INSERT INTO issue (project_id, number, key, title, type, status, priority, created_by, updated_by, status_changed_by)
		 VALUES ($1, 1, 'PROJ-1', 'Work span issue', 'feature', 'doing', 'P2', 'system', 'system', 'system')
		 RETURNING id`,
		projID,
	).Scan(&issueID); err != nil {
		t.Fatalf("seed issue: %v", err)
	}
	if err := st.Pool().QueryRow(ctx,
		`INSERT INTO session (actor_id, session_id, last_host) VALUES ('claude', 'sess-1', 'devbox') RETURNING id`,
	).Scan(&sess1PK); err != nil {
		t.Fatalf("seed session 1: %v", err)
	}
	if err := st.Pool().QueryRow(ctx,
		`INSERT INTO session (actor_id, session_id, last_host) VALUES ('codex', 'sess-2', 'devbox') RETURNING id`,
	).Scan(&sess2PK); err != nil {
		t.Fatalf("seed session 2: %v", err)
	}

	// 1. Two different sessions may hold open spans on the same issue in parallel.
	var span1ID, span2ID int64
	if err := st.Pool().QueryRow(ctx,
		`INSERT INTO work_span (issue_id, session_pk, actor_id, session_id, client_host)
		 VALUES ($1, $2, 'claude', 'sess-1', 'devbox') RETURNING id`,
		issueID, sess1PK,
	).Scan(&span1ID); err != nil {
		t.Fatalf("insert span 1: %v", err)
	}
	if err := st.Pool().QueryRow(ctx,
		`INSERT INTO work_span (issue_id, session_pk, actor_id, session_id, client_host)
		 VALUES ($1, $2, 'codex', 'sess-2', 'devbox') RETURNING id`,
		issueID, sess2PK,
	).Scan(&span2ID); err != nil {
		t.Fatalf("insert parallel span 2: %v", err)
	}

	// 2. Duplicate open span for the same (issue_id, session_pk) is rejected.
	_, err = st.Pool().Exec(ctx,
		`INSERT INTO work_span (issue_id, session_pk, actor_id, session_id, client_host)
		 VALUES ($1, $2, 'claude', 'sess-1', 'devbox')`,
		issueID, sess1PK,
	)
	assertPGCode(t, err, "23505", "duplicate open span for same (issue_id, session_pk)")

	// 3. ended_at / outcome mismatch and unknown outcome are rejected.
	now := time.Now().UTC()
	_, err = st.Pool().Exec(ctx,
		`INSERT INTO work_span (issue_id, session_pk, actor_id, session_id, client_host, ended_at, outcome)
		 VALUES ($1, $2, 'claude', 'sess-1', 'devbox', $3, NULL)`,
		issueID, sess1PK, now,
	)
	assertPGCode(t, err, "23514", "ended_at set without outcome")

	_, err = st.Pool().Exec(ctx,
		`INSERT INTO work_span (issue_id, session_pk, actor_id, session_id, client_host, ended_at, outcome)
		 VALUES ($1, $2, 'claude', 'sess-1', 'devbox', NULL, 'completed')`,
		issueID, sess1PK,
	)
	assertPGCode(t, err, "23514", "outcome set without ended_at")

	_, err = st.Pool().Exec(ctx,
		`INSERT INTO work_span (issue_id, session_pk, actor_id, session_id, client_host, ended_at, outcome)
		 VALUES ($1, $2, 'claude', 'sess-1', 'devbox', $3, 'interrupted')`,
		issueID, sess1PK, now,
	)
	assertPGCode(t, err, "23514", "unknown outcome value")

	// 4. Closing span 1 allows the same session to open a subsequent span on the same issue.
	if _, err := st.Pool().Exec(ctx,
		`UPDATE work_span SET ended_at = $1, outcome = 'completed', summary = 'first pass' WHERE id = $2`,
		now, span1ID,
	); err != nil {
		t.Fatalf("close span 1: %v", err)
	}
	var span1NextID int64
	if err := st.Pool().QueryRow(ctx,
		`INSERT INTO work_span (issue_id, session_pk, actor_id, session_id, client_host, parent_span_id)
		 VALUES ($1, $2, 'claude', 'sess-1', 'devbox', $3) RETURNING id`,
		issueID, sess1PK, span1ID,
	).Scan(&span1NextID); err != nil {
		t.Fatalf("open follow-up span after closing previous: %v", err)
	}

	// 5. Git range and commit constraints + text_pattern_ops prefix lookup.
	baseSHA := "0000000000000000000000000000000000000001"
	headSHA := "abc1234000000000000000000000000000000002"
	intSHA := "def5678000000000000000000000000000000003"

	_, err = st.Pool().Exec(ctx,
		`INSERT INTO work_span_git_range (span_id, kind, repo_id, branch, base_sha)
		 VALUES ($1, 'invalid', 'github.com/org/repo', 'feat/x', $2)`,
		span1ID, baseSHA,
	)
	assertPGCode(t, err, "23514", "invalid git range kind")

	_, err = st.Pool().Exec(ctx,
		`INSERT INTO work_span_git_range (span_id, kind, repo_id, branch, base_sha)
		 VALUES ($1, 'work', 'github.com/org/repo', 'feat/x', 'NOT-A-SHA')`,
		span1ID,
	)
	assertPGCode(t, err, "23514", "invalid base_sha format")

	var rangeID int64
	if err := st.Pool().QueryRow(ctx,
		`INSERT INTO work_span_git_range (span_id, kind, repo_id, branch, base_sha, head_sha, integration_sha, commit_count)
		 VALUES ($1, 'work', 'github.com/org/repo', 'feat/x', $2, $3, $4, 1)
		 RETURNING id`,
		span1ID, baseSHA, headSHA, intSHA,
	).Scan(&rangeID); err != nil {
		t.Fatalf("insert git range: %v", err)
	}

	if _, err := st.Pool().Exec(ctx,
		`INSERT INTO work_span_git_commit (range_id, seq, sha, subject, files_changed, committed_at)
		 VALUES ($1, 0, $2, 'feat: add schema', 3, $3)`,
		rangeID, headSHA, now,
	); err != nil {
		t.Fatalf("insert git commit: %v", err)
	}

	// Duplicate (range_id, sha) is rejected.
	_, err = st.Pool().Exec(ctx,
		`INSERT INTO work_span_git_commit (range_id, seq, sha, subject, files_changed)
		 VALUES ($1, 1, $2, 'dup', 1)`,
		rangeID, headSHA,
	)
	assertPGCode(t, err, "23505", "duplicate (range_id, sha)")

	// Prefix lookup via LIKE 'abc1234%' and integration_sha LIKE 'def5678%'.
	var gotSHA, gotSubject string
	if err := st.Pool().QueryRow(ctx,
		`SELECT sha, subject FROM work_span_git_commit WHERE sha LIKE 'abc1234%'`,
	).Scan(&gotSHA, &gotSubject); err != nil {
		t.Fatalf("prefix lookup on work_span_git_commit.sha: %v", err)
	}
	if gotSHA != headSHA || gotSubject != "feat: add schema" {
		t.Fatalf("prefix lookup = (%q, %q), want (%q, %q)", gotSHA, gotSubject, headSHA, "feat: add schema")
	}

	var gotRangeID int64
	if err := st.Pool().QueryRow(ctx,
		`SELECT id FROM work_span_git_range WHERE integration_sha LIKE 'def5678%'`,
	).Scan(&gotRangeID); err != nil {
		t.Fatalf("prefix lookup on work_span_git_range.integration_sha: %v", err)
	}
	if gotRangeID != rangeID {
		t.Fatalf("integration_sha prefix lookup rangeID = %d, want %d", gotRangeID, rangeID)
	}

	// Deleting a span cascades to git_range and git_commit.
	if _, err := st.Pool().Exec(ctx, `DELETE FROM work_span WHERE id = $1`, span1NextID); err != nil {
		t.Fatalf("delete child span: %v", err)
	}
	if _, err := st.Pool().Exec(ctx, `DELETE FROM work_span WHERE id = $1`, span1ID); err != nil {
		t.Fatalf("delete span 1: %v", err)
	}
	var remRanges, remCommits int
	if err := st.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM work_span_git_range WHERE span_id = $1`, span1ID).Scan(&remRanges); err != nil {
		t.Fatalf("count remaining ranges: %v", err)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM work_span_git_commit WHERE range_id = $1`, rangeID).Scan(&remCommits); err != nil {
		t.Fatalf("count remaining commits: %v", err)
	}
	if remRanges != 0 || remCommits != 0 {
		t.Fatalf("cascade delete left ranges=%d commits=%d, want 0, 0", remRanges, remCommits)
	}
}
