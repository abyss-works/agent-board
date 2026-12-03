package pg

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func applyMigrationsUpTo(t *testing.T, ctx context.Context, dsn string, files []string) {
	t.Helper()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect pre-0003 pool: %v", err)
	}
	defer pool.Close()

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin pre-0003 tx: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			name       TEXT NOT NULL,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	for i, name := range files {
		body, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, i+1, name); err != nil {
			t.Fatalf("record %s: %v", name, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit pre-0003 migrations: %v", err)
	}
}

func TestMigration0003FreshEmptyDB(t *testing.T) {
	baseDSN := testPGDSN(t)
	dsn := createIsolatedTestDB(t, baseDSN)
	ctx := context.Background()

	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("Open fresh DB: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Verify schema_migrations recorded version 3.
	var migName string
	if err := st.Pool().QueryRow(ctx, `SELECT name FROM schema_migrations WHERE version = 3`).Scan(&migName); err != nil {
		t.Fatalf("migration version 3 not recorded: %v", err)
	}
	if migName != "0003_session_attribution_and_actor_registry.sql" {
		t.Fatalf("migration 3 name = %q, want 0003_session_attribution_and_actor_registry.sql", migName)
	}

	// Verify the 4 generic built-in agent actors were seeded active with updated_at = created_at.
	rows, err := st.Pool().Query(ctx, `SELECT id, kind, active, created_at, updated_at, updated_by FROM actor ORDER BY id`)
	if err != nil {
		t.Fatalf("query actors: %v", err)
	}
	type actorRow struct {
		id        string
		kind      string
		active    bool
		createdAt time.Time
		updatedAt time.Time
		updatedBy sql.NullString
	}
	gotActors := map[string]actorRow{}
	for rows.Next() {
		var r actorRow
		if err := rows.Scan(&r.id, &r.kind, &r.active, &r.createdAt, &r.updatedAt, &r.updatedBy); err != nil {
			rows.Close()
			t.Fatalf("scan actor: %v", err)
		}
		gotActors[r.id] = r
	}
	rows.Close()

	wantSeeded := []string{"claude", "codex", "gemini", "system"}
	if len(gotActors) != len(wantSeeded) {
		t.Fatalf("seeded actor count = %d (%v), want %d (%v)", len(gotActors), gotActors, len(wantSeeded), wantSeeded)
	}
	for _, id := range wantSeeded {
		r, ok := gotActors[id]
		if !ok {
			t.Errorf("missing seeded actor %q", id)
			continue
		}
		if r.kind != "agent" || !r.active || r.updatedBy.Valid || !r.createdAt.Equal(r.updatedAt) {
			t.Errorf("seeded actor %q = %+v, want kind=agent active=true updated_by=NULL updated_at=created_at", id, r)
		}
	}

	// Verify key new columns exist across tables.
	wantColumns := [][2]string{
		{"actor", "active"},
		{"actor", "updated_at"},
		{"actor", "updated_by"},
		{"session", "id"},
		{"session", "user_id"},
		{"activity", "session_pk"},
		{"activity", "user_id"},
		{"document_activity", "session_pk"},
		{"document_activity", "user_id"},
		{"resource_activity", "session_pk"},
		{"resource_activity", "user_id"},
		{"spec_revision", "session_pk"},
		{"spec_revision", "user_id"},
		{"message", "session_pk"},
		{"message", "user_id"},
		{"message", "deleted_session_pk"},
		{"message", "deleted_host"},
		{"message_read", "session_pk"},
		{"message_read", "user_id"},
		{"issue_claim", "session_pk"},
		{"issue_claim", "user_id"},
		{"issue_claim", "client_host"},
		{"project", "created_session_id"},
		{"project", "updated_session_id"},
		{"epic", "created_session_id"},
		{"epic", "updated_session_id"},
		{"milestone", "created_session_id"},
		{"milestone", "updated_session_id"},
		{"spec_document", "created_session_id"},
		{"spec_document", "updated_session_id"},
		{"record_document", "created_session_id"},
		{"record_document", "updated_session_id"},
		{"issue", "created_session_id"},
		{"issue", "updated_session_id"},
		{"issue", "last_worked_session_id"},
		{"issue", "completed_session_id"},
		{"issue", "status_changed_session_id"},
		{"issue", "verified_session_id"},
		{"graph_edge", "created_by"},
		{"graph_edge", "created_session_id"},
		{"graph_edge", "decided_session_id"},
	}
	for _, col := range wantColumns {
		var exists bool
		err := st.Pool().QueryRow(ctx,
			`SELECT EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2
			)`, col[0], col[1],
		).Scan(&exists)
		if err != nil || !exists {
			t.Errorf("column %s.%s missing (exists=%v, err=%v)", col[0], col[1], exists, err)
		}
	}

	// Verify supporting indexes exist.
	wantIndexes := []string{
		"idx_record_document_created_session",
		"idx_issue_last_worked_session",
		"idx_activity_session_pk",
		"idx_document_activity_session_pk",
		"idx_issue_claim_session_pk",
	}
	for _, idx := range wantIndexes {
		var exists bool
		err := st.Pool().QueryRow(ctx,
			`SELECT EXISTS (
				SELECT 1 FROM pg_indexes
				WHERE schemaname = 'public' AND indexname = $1
			)`, idx,
		).Scan(&exists)
		if err != nil || !exists {
			t.Errorf("index %s missing (exists=%v, err=%v)", idx, exists, err)
		}
	}

	// Verify idempotent re-open.
	st2, err := Open(ctx, dsn, 2)
	if err != nil {
		t.Fatalf("re-open fresh DB: %v", err)
	}
	_ = st2.Close()
}

func TestMigration0003PreExistingDBBackfill(t *testing.T) {
	baseDSN := testPGDSN(t)
	dsn := createIsolatedTestDB(t, baseDSN)
	ctx := context.Background()

	// Step 1: Apply only 0001 and 0002 to simulate a pre-0003 production DB.
	applyMigrationsUpTo(t, ctx, dsn, []string{
		"0001_init.sql",
		"0002_activity_body_raw.sql",
	})

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect pre-0003 pool: %v", err)
	}
	defer pool.Close()

	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	t1 := base.Add(1 * time.Minute)
	t2 := base.Add(2 * time.Minute)
	t3 := base.Add(3 * time.Minute)
	t4 := base.Add(4 * time.Minute)
	t5 := base.Add(5 * time.Minute)
	t6 := base.Add(6 * time.Minute)

	// Seed pre-0003 actors (including a custom agent not in the 4 built-ins).
	for _, a := range []struct {
		id, kind string
		at       time.Time
	}{
		{"owner", "user", base},
		{"claude", "agent", base.Add(10 * time.Second)},
		{"customagent", "agent", base.Add(20 * time.Second)},
	} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO actor (id, kind, created_at) VALUES ($1, $2, $3)`,
			a.id, a.kind, a.at,
		); err != nil {
			t.Fatalf("seed actor %s: %v", a.id, err)
		}
	}

	// Seed one pre-existing session row to verify ON CONFLICT DO NOTHING preserves it.
	if _, err := pool.Exec(ctx,
		`INSERT INTO session (actor_id, session_id, first_seen_at, last_seen_at, last_host, updated_at)
		 VALUES ('owner', 's-existing', $1, $2, 'preexisting-host', $2)`,
		t1, t2,
	); err != nil {
		t.Fatalf("seed existing session: %v", err)
	}

	// Seed project, epic, milestone and their resource_activity rows.
	var projectID, epicID, milestoneID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO project (key, name, created_at, updated_at, created_by, updated_by)
		 VALUES ('MIG', 'Migration Test', $1, $2, 'owner', 'claude') RETURNING id`,
		t1, t2,
	).Scan(&projectID); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO epic (project_id, key, title, created_at, updated_at, created_by, updated_by)
		 VALUES ($1, 'MIG-E1', 'Epic One', $2, $3, 'owner', 'claude') RETURNING id`,
		projectID, t1, t2,
	).Scan(&epicID); err != nil {
		t.Fatalf("seed epic: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO milestone (project_id, name, created_at, updated_at, created_by, updated_by)
		 VALUES ($1, 'M1', $2, $3, 'owner', 'claude') RETURNING id`,
		projectID, t1, t2,
	).Scan(&milestoneID); err != nil {
		t.Fatalf("seed milestone: %v", err)
	}

	for _, ra := range []struct {
		res, kind, actor, sess, host string
		resID                        int64
		at                           time.Time
	}{
		{"project", "created", "owner", "s-res-create", "host-a", projectID, t1},
		{"project", "updated", "claude", "s-res-update", "host-b", projectID, t2},
		{"epic", "created", "owner", "s-res-create", "host-a", epicID, t1},
		{"epic", "updated", "claude", "s-res-update", "host-b", epicID, t2},
		{"milestone", "created", "owner", "s-res-create", "host-a", milestoneID, t1},
		{"milestone", "updated", "claude", "s-res-update", "host-b", milestoneID, t2},
	} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO resource_activity (project_id, resource, resource_id, kind, actor_id, session_id, client_host, at, changes)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, '{}'::jsonb)`,
			projectID, ra.res, ra.resID, ra.kind, ra.actor, ra.sess, ra.host, ra.at,
		); err != nil {
			t.Fatalf("seed resource_activity %s/%s: %v", ra.res, ra.kind, err)
		}
	}

	// Seed 4 issues:
	// - issue1: done + verified with full lifecycle activities
	// - issue2: moved to done then reopened to backlog (completed_session_id must stay NULL)
	// - issue3: activity with empty session_id (must not fail or create blank session)
	// - issue4: review status (completed_session_id must backfill from review transition)
	var issue1ID, issue2ID, issue3ID, issue4ID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO issue (project_id, number, key, title, type, status, priority, verification_state, verified_at, verified_by, created_at, updated_at, status_changed_at, status_changed_by, created_by, updated_by)
		 VALUES ($1, 1, 'MIG-1', 'Done Issue', 'feature', 'done', 'P1', 'verified', $4, 'owner', $2, $4, $3, 'claude', 'owner', 'owner') RETURNING id`,
		projectID, t1, t4, t5,
	).Scan(&issue1ID); err != nil {
		t.Fatalf("seed issue1: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO issue (project_id, number, key, title, type, status, priority, created_at, updated_at, status_changed_at, status_changed_by, created_by, updated_by)
		 VALUES ($1, 2, 'MIG-2', 'Reopened Issue', 'bug', 'backlog', 'P1', $2, $3, $3, 'owner', 'owner', 'owner') RETURNING id`,
		projectID, t1, t3,
	).Scan(&issue2ID); err != nil {
		t.Fatalf("seed issue2: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO issue (project_id, number, key, title, type, status, priority, created_at, updated_at, status_changed_at, status_changed_by, created_by, updated_by)
		 VALUES ($1, 3, 'MIG-3', 'Blank Session Issue', 'idea', 'backlog', 'P3', $2, $2, $2, 'owner', 'owner', 'owner') RETURNING id`,
		projectID, t1,
	).Scan(&issue3ID); err != nil {
		t.Fatalf("seed issue3: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO issue (project_id, number, key, title, type, status, priority, created_at, updated_at, status_changed_at, status_changed_by, created_by, updated_by)
		 VALUES ($1, 4, 'MIG-4', 'Review Issue', 'feature', 'review', 'P2', $2, $3, $3, 'claude', 'owner', 'claude') RETURNING id`,
		projectID, t1, t2,
	).Scan(&issue4ID); err != nil {
		t.Fatalf("seed issue4: %v", err)
	}

	// Seed activities across issue1, issue2, issue3, issue4.
	for _, act := range []struct {
		issueID                       int64
		kind, actor, sess, host, chgs string
		at                            time.Time
	}{
		{issue1ID, "created", "owner", "s-iss-create", "host-create", `{"status":{"to":"backlog"}}`, t1},
		{issue1ID, "updated", "claude", "s-iss-work", "host-work-old", `{"status":{"from":"backlog","to":"doing"}}`, t2},
		{issue1ID, "commented", "claude", "s-iss-work", "host-work-new", ``, t3},
		{issue1ID, "updated", "claude", "s-iss-done", "host-done", `{"status":{"from":"doing","to":"done"}}`, t4},
		{issue1ID, "updated", "owner", "s-iss-verify", "host-verify", `{"verification_state":{"from":"pending","to":"verified"}}`, t5},
		{issue2ID, "created", "owner", "s-iss2-a", "host-2a", `{"status":{"to":"backlog"}}`, t1},
		{issue2ID, "updated", "claude", "s-iss2-b", "host-2b", `{"status":{"from":"backlog","to":"done"}}`, t2},
		{issue2ID, "updated", "owner", "s-iss2-c", "host-2c", `{"status":{"from":"done","to":"backlog"}}`, t3},
		{issue3ID, "created", "owner", "", "host-empty", `{"status":{"to":"backlog"}}`, t1},
		{issue4ID, "created", "owner", "s-iss4-a", "host-4a", `{"status":{"to":"backlog"}}`, t1},
		{issue4ID, "updated", "claude", "s-iss4-b", "host-4b", `{"status":{"from":"backlog","to":"review"}}`, t2},
	} {
		var chgArg any
		if act.chgs != "" {
			chgArg = act.chgs
		}
		if _, err := pool.Exec(ctx,
			`INSERT INTO activity (issue_id, kind, actor_id, session_id, client_host, at, changes)
			 VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb)`,
			act.issueID, act.kind, act.actor, act.sess, act.host, act.at, chgArg,
		); err != nil {
			t.Fatalf("seed activity: %v", err)
		}
	}

	// Seed spec_document + spec_revision + document_activity.
	var specDocID, rev1ID, rev2ID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO spec_document (project_id, slug, kind, title, created_at, created_by, updated_at, updated_by)
		 VALUES ($1, 'arch', 'spec', 'Architecture', $2, 'owner', $3, 'claude') RETURNING id`,
		projectID, t1, t2,
	).Scan(&specDocID); err != nil {
		t.Fatalf("seed spec_document: %v", err)
	}
	sha := sha256Hex("spec content")
	if err := pool.QueryRow(ctx,
		`INSERT INTO spec_revision (spec_document_id, revision_no, title, content, sha256, size_bytes, created_at, created_by, session_id, client_host)
		 VALUES ($1, 1, 'Architecture', 'v1', $2, 2, $3, 'owner', 's-spec-1', 'spec-host-1') RETURNING id`,
		specDocID, sha, t1,
	).Scan(&rev1ID); err != nil {
		t.Fatalf("seed spec_revision 1: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO spec_revision (spec_document_id, revision_no, title, content, sha256, size_bytes, created_at, created_by, session_id, client_host)
		 VALUES ($1, 2, 'Architecture v2', 'v2', $2, 2, $3, 'claude', 's-spec-2', 'spec-host-2') RETURNING id`,
		specDocID, sha, t2,
	).Scan(&rev2ID); err != nil {
		t.Fatalf("seed spec_revision 2: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE spec_document SET current_revision_id = $1 WHERE id = $2`, rev2ID, specDocID); err != nil {
		t.Fatalf("update spec current_revision_id: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO document_activity (target_type, target_id, actor_id, session_id, client_host, at, changes)
		 VALUES ('spec', $1, 'owner', 's-spec-1', 'spec-host-1', $2, '{}'::jsonb),
		        ('spec', $1, 'claude', 's-spec-2', 'spec-host-2', $3, '{}'::jsonb)`,
		specDocID, t1, t2,
	); err != nil {
		t.Fatalf("seed spec document_activity: %v", err)
	}

	// Seed record_document + document_activity.
	var recDocID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO record_document (project_id, name, kind, title, sha256, size_bytes, content, created_at, created_by, updated_at, updated_by)
		 VALUES ($1, '2026-11-01-1000-decision-mig.md', 'decision', 'Migration Decision', $2, 4, 'body', $3, 'owner', $4, 'claude') RETURNING id`,
		projectID, sha, t1, t2,
	).Scan(&recDocID); err != nil {
		t.Fatalf("seed record_document: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO document_activity (target_type, target_id, actor_id, session_id, client_host, at, changes)
		 VALUES ('record', $1, 'owner', 's-rec-1', 'rec-host-1', $2, '{}'::jsonb),
		        ('record', $1, 'claude', 's-rec-2', 'rec-host-2', $3, '{"archived":{"from":false,"to":true}}'::jsonb)`,
		recDocID, t1, t2,
	); err != nil {
		t.Fatalf("seed record document_activity: %v", err)
	}

	// Seed message + message_read.
	var msgID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO message (project_id, title, body, created_at, created_by, created_session, created_host, expires_at)
		 VALUES ($1, 'Hello', 'World', $2, 'claude', 's-msg-1', 'msg-host-1', $3) RETURNING id`,
		projectID, t1, t6.Add(24*time.Hour),
	).Scan(&msgID); err != nil {
		t.Fatalf("seed message: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO message_read (message_id, reader, read_at, read_by, read_session, read_host)
		 VALUES ($1, 'owner-reader', $2, 'owner', 's-read-1', 'read-host-1')`,
		msgID, t2,
	); err != nil {
		t.Fatalf("seed message_read: %v", err)
	}

	// Seed issue_claim:
	// 1) claim-only orphan pair (customagent, s-claim-only) -> must get session.last_host = 'unknown'
	// 2) claim for (claude, s-iss-work) at t6 > t3 -> must keep session.last_host = 'host-work-new' while extending last_seen_at to t6
	if _, err := pool.Exec(ctx,
		`INSERT INTO issue_claim (issue_id, actor_id, session_id, claimed_at, released_at, outcome)
		 VALUES ($1, 'customagent', 's-claim-only', $2, $3, 'abandoned')`,
		issue2ID, t1, t2,
	); err != nil {
		t.Fatalf("seed orphan issue_claim: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO issue_claim (issue_id, actor_id, session_id, claimed_at, released_at, outcome)
		 VALUES ($1, 'claude', 's-iss-work', $2, $2, 'done')`,
		issue1ID, t6,
	); err != nil {
		t.Fatalf("seed mixed issue_claim: %v", err)
	}

	// Seed graph_edge.
	var edgeID int64
	if err := pool.QueryRow(ctx,
		`INSERT INTO graph_edge (project_id, source_type, source_id, target_type, target_id, kind, origin, status, created_at)
		 VALUES ($1, 'record', $2, 'issue', $3, 'about', 'explicit', 'confirmed', $4) RETURNING id`,
		projectID, recDocID, issue1ID, t1,
	).Scan(&edgeID); err != nil {
		t.Fatalf("seed graph_edge: %v", err)
	}

	// Step 2: Run Open(), which applies 0003 migration.
	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("Open (apply 0003): %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Helper to fetch session row by natural key.
	type sessInfo struct {
		id          int64
		firstSeenAt time.Time
		lastSeenAt  time.Time
		updatedAt   time.Time
		lastHost    string
		userID      sql.NullString
	}
	getSession := func(actor, sid string) sessInfo {
		t.Helper()
		var s sessInfo
		err := st.Pool().QueryRow(ctx,
			`SELECT id, first_seen_at, last_seen_at, updated_at, last_host, user_id
			 FROM session WHERE actor_id = $1 AND session_id = $2`,
			actor, sid,
		).Scan(&s.id, &s.firstSeenAt, &s.lastSeenAt, &s.updatedAt, &s.lastHost, &s.userID)
		if err != nil {
			t.Fatalf("getSession(%s, %s): %v", actor, sid, err)
		}
		return s
	}

	// Verify actor backfill: existing actors stay active with updated_at = created_at; built-ins seeded.
	for _, id := range []string{"owner", "claude", "customagent", "system", "codex", "gemini"} {
		var active bool
		var createdAt, updatedAt time.Time
		if err := st.Pool().QueryRow(ctx, `SELECT active, created_at, updated_at FROM actor WHERE id = $1`, id).Scan(&active, &createdAt, &updatedAt); err != nil {
			t.Fatalf("query actor %s: %v", id, err)
		}
		if !active || !createdAt.Equal(updatedAt) {
			t.Errorf("actor %s: active=%v created_at=%v updated_at=%v", id, active, createdAt, updatedAt)
		}
	}

	// Verify pre-existing session was preserved, assigned a positive surrogate id, and got user_id = 'owner'.
	sExisting := getSession("owner", "s-existing")
	if sExisting.id <= 0 || sExisting.lastHost != "preexisting-host" || !sExisting.userID.Valid || sExisting.userID.String != "owner" {
		t.Errorf("pre-existing session = %+v, want id>0 host=preexisting-host user_id=owner", sExisting)
	}

	// Verify issue_claim-only orphan session gets last_host = 'unknown' and user_id = NULL.
	sClaimOnly := getSession("customagent", "s-claim-only")
	if sClaimOnly.lastHost != "unknown" || !sClaimOnly.firstSeenAt.Equal(t1) || !sClaimOnly.lastSeenAt.Equal(t1) || !sClaimOnly.updatedAt.Equal(t1) || sClaimOnly.userID.Valid {
		t.Errorf("claim-only session = %+v, want host=unknown first/last/updated=%v user_id=NULL", sClaimOnly, t1)
	}

	// Verify mixed session (activity at t2/t3 + claim at t6) picks latest non-empty host ('host-work-new') and max(at)=t6.
	sIssWork := getSession("claude", "s-iss-work")
	if sIssWork.lastHost != "host-work-new" || !sIssWork.firstSeenAt.Equal(t2) || !sIssWork.lastSeenAt.Equal(t6) || !sIssWork.updatedAt.Equal(t6) || sIssWork.userID.Valid {
		t.Errorf("s-iss-work = %+v, want host=host-work-new first=%v last=%v user_id=NULL", sIssWork, t2, t6)
	}

	// Verify blank session_id did NOT create an empty session row.
	var emptySessCount int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM session WHERE session_id = ''`).Scan(&emptySessCount); err != nil {
		t.Fatalf("count empty sessions: %v", err)
	}
	if emptySessCount != 0 {
		t.Errorf("empty session rows = %d, want 0", emptySessCount)
	}

	// Verify orphan sessions from all 7 tables were created with expected hosts and user_ids.
	sResCreate := getSession("owner", "s-res-create")
	sResUpdate := getSession("claude", "s-res-update")
	sIssCreate := getSession("owner", "s-iss-create")
	sIssDone := getSession("claude", "s-iss-done")
	sIssVerify := getSession("owner", "s-iss-verify")
	sIss2A := getSession("owner", "s-iss2-a")
	sIss2C := getSession("owner", "s-iss2-c")
	sSpec1 := getSession("owner", "s-spec-1")
	sSpec2 := getSession("claude", "s-spec-2")
	sRec1 := getSession("owner", "s-rec-1")
	sRec2 := getSession("claude", "s-rec-2")
	sMsg1 := getSession("claude", "s-msg-1")
	sRead1 := getSession("owner", "s-read-1")

	if sMsg1.lastHost != "msg-host-1" || sRead1.lastHost != "read-host-1" || !sRead1.userID.Valid || sRead1.userID.String != "owner" {
		t.Errorf("message/read sessions mismatch: msg=%+v read=%+v", sMsg1, sRead1)
	}

	// Verify history tables session_pk & user_id backfill.
	var claimPK sql.NullInt64
	var claimUser, claimHost sql.NullString
	if err := st.Pool().QueryRow(ctx,
		`SELECT session_pk, user_id, client_host FROM issue_claim WHERE actor_id = 'customagent' AND session_id = 's-claim-only'`,
	).Scan(&claimPK, &claimUser, &claimHost); err != nil {
		t.Fatalf("query orphan issue_claim: %v", err)
	}
	if !claimPK.Valid || claimPK.Int64 != sClaimOnly.id || claimUser.Valid || claimHost.Valid {
		t.Errorf("orphan issue_claim = (pk=%v user=%v host=%v), want pk=%d user=NULL host=NULL", claimPK, claimUser, claimHost, sClaimOnly.id)
	}

	var blankActPK sql.NullInt64
	var blankActUser sql.NullString
	if err := st.Pool().QueryRow(ctx,
		`SELECT session_pk, user_id FROM activity WHERE issue_id = $1`, issue3ID,
	).Scan(&blankActPK, &blankActUser); err != nil {
		t.Fatalf("query blank-session activity: %v", err)
	}
	if blankActPK.Valid || !blankActUser.Valid || blankActUser.String != "owner" {
		t.Errorf("blank-session activity = (pk=%v user=%v), want pk=NULL user=owner", blankActPK, blankActUser)
	}

	var msgPK sql.NullInt64
	var msgDelPK sql.NullInt64
	var msgDelHost sql.NullString
	if err := st.Pool().QueryRow(ctx,
		`SELECT session_pk, deleted_session_pk, deleted_host FROM message WHERE id = $1`, msgID,
	).Scan(&msgPK, &msgDelPK, &msgDelHost); err != nil {
		t.Fatalf("query message: %v", err)
	}
	if !msgPK.Valid || msgPK.Int64 != sMsg1.id || msgDelPK.Valid || msgDelHost.Valid {
		t.Errorf("message = (pk=%v del_pk=%v del_host=%v), want pk=%d del=NULL", msgPK, msgDelPK, msgDelHost, sMsg1.id)
	}

	var readPK sql.NullInt64
	var readUser sql.NullString
	if err := st.Pool().QueryRow(ctx,
		`SELECT session_pk, user_id FROM message_read WHERE message_id = $1 AND reader = 'owner-reader'`, msgID,
	).Scan(&readPK, &readUser); err != nil {
		t.Fatalf("query message_read: %v", err)
	}
	if !readPK.Valid || readPK.Int64 != sRead1.id || !readUser.Valid || readUser.String != "owner" {
		t.Errorf("message_read = (pk=%v user=%v), want pk=%d user=owner", readPK, readUser, sRead1.id)
	}

	var rev1PK sql.NullInt64
	var rev1User sql.NullString
	if err := st.Pool().QueryRow(ctx, `SELECT session_pk, user_id FROM spec_revision WHERE id = $1`, rev1ID).Scan(&rev1PK, &rev1User); err != nil {
		t.Fatalf("query spec_revision 1: %v", err)
	}
	if !rev1PK.Valid || rev1PK.Int64 != sSpec1.id || !rev1User.Valid || rev1User.String != "owner" {
		t.Errorf("spec_revision 1 = (pk=%v user=%v), want pk=%d user=owner", rev1PK, rev1User, sSpec1.id)
	}

	// Verify state tables reverse-backfill: project, epic, milestone.
	checkPair := func(table string, id, wantCreated, wantUpdated int64) {
		t.Helper()
		var cID, uID sql.NullInt64
		if err := st.Pool().QueryRow(ctx, `SELECT created_session_id, updated_session_id FROM `+table+` WHERE id = $1`, id).Scan(&cID, &uID); err != nil {
			t.Fatalf("query %s(%d): %v", table, id, err)
		}
		if !cID.Valid || cID.Int64 != wantCreated || !uID.Valid || uID.Int64 != wantUpdated {
			t.Errorf("%s(%d) sessions = (%v, %v), want (%d, %d)", table, id, cID, uID, wantCreated, wantUpdated)
		}
	}
	checkPair("project", projectID, sResCreate.id, sResUpdate.id)
	checkPair("epic", epicID, sResCreate.id, sResUpdate.id)
	checkPair("milestone", milestoneID, sResCreate.id, sResUpdate.id)
	checkPair("spec_document", specDocID, sSpec1.id, sSpec2.id)
	checkPair("record_document", recDocID, sRec1.id, sRec2.id)

	// Verify issue1 summary session FKs.
	var i1Created, i1Updated, i1LastWorked, i1Completed, i1StatusChanged, i1Verified sql.NullInt64
	if err := st.Pool().QueryRow(ctx,
		`SELECT created_session_id, updated_session_id, last_worked_session_id, completed_session_id, status_changed_session_id, verified_session_id
		 FROM issue WHERE id = $1`, issue1ID,
	).Scan(&i1Created, &i1Updated, &i1LastWorked, &i1Completed, &i1StatusChanged, &i1Verified); err != nil {
		t.Fatalf("query issue1 sessions: %v", err)
	}
	if i1Created.Int64 != sIssCreate.id ||
		i1Updated.Int64 != sIssVerify.id ||
		i1LastWorked.Int64 != sIssVerify.id ||
		i1Completed.Int64 != sIssDone.id ||
		i1StatusChanged.Int64 != sIssDone.id ||
		i1Verified.Int64 != sIssVerify.id {
		t.Errorf("issue1 sessions = (created=%v updated=%v last_worked=%v completed=%v status_changed=%v verified=%v), want (%d, %d, %d, %d, %d, %d)",
			i1Created, i1Updated, i1LastWorked, i1Completed, i1StatusChanged, i1Verified,
			sIssCreate.id, sIssVerify.id, sIssVerify.id, sIssDone.id, sIssDone.id, sIssVerify.id)
	}

	// Verify issue2 (reopened to backlog) has NULL completed_session_id & verified_session_id.
	var i2Created, i2Updated, i2LastWorked, i2Completed, i2StatusChanged, i2Verified sql.NullInt64
	if err := st.Pool().QueryRow(ctx,
		`SELECT created_session_id, updated_session_id, last_worked_session_id, completed_session_id, status_changed_session_id, verified_session_id
		 FROM issue WHERE id = $1`, issue2ID,
	).Scan(&i2Created, &i2Updated, &i2LastWorked, &i2Completed, &i2StatusChanged, &i2Verified); err != nil {
		t.Fatalf("query issue2 sessions: %v", err)
	}
	if i2Created.Int64 != sIss2A.id ||
		i2Updated.Int64 != sIss2C.id ||
		i2LastWorked.Int64 != sIss2C.id ||
		i2Completed.Valid ||
		i2StatusChanged.Int64 != sIss2C.id ||
		i2Verified.Valid {
		t.Errorf("issue2 sessions = (created=%v updated=%v last_worked=%v completed=%v status_changed=%v verified=%v), want (%d, %d, %d, NULL, %d, NULL)",
			i2Created, i2Updated, i2LastWorked, i2Completed, i2StatusChanged, i2Verified,
			sIss2A.id, sIss2C.id, sIss2C.id, sIss2C.id)
	}

	// Verify issue4 (review status) backfills completed_session_id from review transition.
	sIss4A := getSession("owner", "s-iss4-a")
	sIss4B := getSession("claude", "s-iss4-b")
	var i4Created, i4Completed sql.NullInt64
	if err := st.Pool().QueryRow(ctx,
		`SELECT created_session_id, completed_session_id FROM issue WHERE id = $1`, issue4ID,
	).Scan(&i4Created, &i4Completed); err != nil {
		t.Fatalf("query issue4 sessions: %v", err)
	}
	if i4Created.Int64 != sIss4A.id || i4Completed.Int64 != sIss4B.id {
		t.Errorf("issue4 sessions = (%v, %v), want (%d, %d)", i4Created, i4Completed, sIss4A.id, sIss4B.id)
	}

	// Verify graph_edge new columns exist and remain NULL on historical row.
	var edgeCreatedBy sql.NullString
	var edgeCreatedSess, edgeDecidedSess sql.NullInt64
	if err := st.Pool().QueryRow(ctx,
		`SELECT created_by, created_session_id, decided_session_id FROM graph_edge WHERE id = $1`, edgeID,
	).Scan(&edgeCreatedBy, &edgeCreatedSess, &edgeDecidedSess); err != nil {
		t.Fatalf("query graph_edge: %v", err)
	}
	if edgeCreatedBy.Valid || edgeCreatedSess.Valid || edgeDecidedSess.Valid {
		t.Errorf("historical graph_edge = (%v, %v, %v), want all NULL", edgeCreatedBy, edgeCreatedSess, edgeDecidedSess)
	}
}
