package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// defaultSeededActors lists the built-in actors seeded by PostgreSQL migration
// 0003 that are expected to exist in an otherwise empty target database.
var defaultSeededActors = []string{"system", "claude", "codex", "gemini"}

// backfillSessionAttributionTx runs the same idempotent session-attribution
// backfill as PostgreSQL migration 0003 after SQLite rows have been loaded
// into a freshly migrated database:
//  1. Create orphan (actor_id, session_id) sessions observed in history and
//     collaboration tables (using last_host = 'unknown' when only issue_claim
//     references a session).
//  2. Populate session.user_id for user-kind actors.
//  3. Populate session_pk and user_id across all 7 history/collaboration tables.
//  4. Reverse-backfill summary session FKs across the 6 state tables.
func backfillSessionAttributionTx(ctx context.Context, tx pgx.Tx) error {
	steps := []struct {
		name string
		sql  string
	}{
		{
			name: "orphan sessions from history tables",
			sql: `
WITH raw_events AS (
    SELECT actor_id, session_id, NULLIF(client_host, '') AS client_host, at
    FROM activity
    UNION ALL
    SELECT actor_id, session_id, NULLIF(client_host, '') AS client_host, at
    FROM document_activity
    UNION ALL
    SELECT actor_id, session_id, NULLIF(client_host, '') AS client_host, at
    FROM resource_activity
    UNION ALL
    SELECT created_by AS actor_id, session_id, NULLIF(client_host, '') AS client_host, created_at AS at
    FROM spec_revision
    UNION ALL
    SELECT created_by AS actor_id, created_session AS session_id, NULLIF(created_host, '') AS client_host, created_at AS at
    FROM message
    UNION ALL
    SELECT read_by AS actor_id, read_session AS session_id, NULLIF(read_host, '') AS client_host, read_at AS at
    FROM message_read
    UNION ALL
    SELECT actor_id, session_id, NULL::TEXT AS client_host, claimed_at AS at
    FROM issue_claim
),
valid_events AS (
    SELECT e.actor_id, e.session_id, e.client_host, e.at
    FROM raw_events e
    WHERE e.actor_id IS NOT NULL AND e.actor_id <> ''
      AND e.session_id IS NOT NULL AND e.session_id <> ''
      AND EXISTS (SELECT 1 FROM actor a WHERE a.id = e.actor_id)
),
session_bounds AS (
    SELECT
        actor_id,
        session_id,
        MIN(at) AS first_seen_at,
        MAX(at) AS last_seen_at
    FROM valid_events
    GROUP BY actor_id, session_id
),
latest_host AS (
    SELECT DISTINCT ON (actor_id, session_id)
        actor_id,
        session_id,
        client_host
    FROM valid_events
    WHERE client_host IS NOT NULL
    ORDER BY actor_id, session_id, at DESC, client_host ASC
)
INSERT INTO session (actor_id, session_id, first_seen_at, last_seen_at, last_host, updated_at)
SELECT
    b.actor_id,
    b.session_id,
    b.first_seen_at,
    b.last_seen_at,
    COALESCE(h.client_host, 'unknown') AS last_host,
    b.last_seen_at AS updated_at
FROM session_bounds b
LEFT JOIN latest_host h
    ON h.actor_id = b.actor_id AND h.session_id = b.session_id
ON CONFLICT (actor_id, session_id) DO NOTHING`,
		},
		{
			name: "session.user_id",
			sql: `
UPDATE session s
SET user_id = a.id
FROM actor a
WHERE s.actor_id = a.id
  AND a.kind = 'user'
  AND s.user_id IS NULL`,
		},
		{
			name: "activity.session_pk",
			sql: `
UPDATE activity t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.actor_id = s.actor_id
  AND t.session_id = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL))`,
		},
		{
			name: "activity.user_id",
			sql: `
UPDATE activity t
SET user_id = a.id
FROM actor a
WHERE t.actor_id = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL`,
		},
		{
			name: "document_activity.session_pk",
			sql: `
UPDATE document_activity t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.actor_id = s.actor_id
  AND t.session_id = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL))`,
		},
		{
			name: "document_activity.user_id",
			sql: `
UPDATE document_activity t
SET user_id = a.id
FROM actor a
WHERE t.actor_id = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL`,
		},
		{
			name: "resource_activity.session_pk",
			sql: `
UPDATE resource_activity t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.actor_id = s.actor_id
  AND t.session_id = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL))`,
		},
		{
			name: "resource_activity.user_id",
			sql: `
UPDATE resource_activity t
SET user_id = a.id
FROM actor a
WHERE t.actor_id = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL`,
		},
		{
			name: "spec_revision.session_pk",
			sql: `
UPDATE spec_revision t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.created_by = s.actor_id
  AND t.session_id = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL))`,
		},
		{
			name: "spec_revision.user_id",
			sql: `
UPDATE spec_revision t
SET user_id = a.id
FROM actor a
WHERE t.created_by = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL`,
		},
		{
			name: "message.session_pk",
			sql: `
UPDATE message t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.created_by = s.actor_id
  AND t.created_session = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL))`,
		},
		{
			name: "message.user_id",
			sql: `
UPDATE message t
SET user_id = a.id
FROM actor a
WHERE t.created_by = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL`,
		},
		{
			name: "message_read.session_pk",
			sql: `
UPDATE message_read t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.read_by = s.actor_id
  AND t.read_session = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL))`,
		},
		{
			name: "message_read.user_id",
			sql: `
UPDATE message_read t
SET user_id = a.id
FROM actor a
WHERE t.read_by = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL`,
		},
		{
			name: "issue_claim.session_pk",
			sql: `
UPDATE issue_claim t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.actor_id = s.actor_id
  AND t.session_id = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL))`,
		},
		{
			name: "issue_claim.user_id",
			sql: `
UPDATE issue_claim t
SET user_id = a.id
FROM actor a
WHERE t.actor_id = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL`,
		},
		{
			name: "project summary sessions",
			sql: `
WITH earliest AS (
    SELECT DISTINCT ON (resource_id) resource_id, session_pk
    FROM resource_activity
    WHERE resource = 'project' AND session_pk IS NOT NULL
    ORDER BY resource_id, CASE WHEN kind = 'created' THEN 0 ELSE 1 END, at ASC, id ASC
),
latest AS (
    SELECT DISTINCT ON (resource_id) resource_id, session_pk
    FROM resource_activity
    WHERE resource = 'project' AND session_pk IS NOT NULL
    ORDER BY resource_id, at DESC, id DESC
)
UPDATE project p
SET
    created_session_id = COALESCE(p.created_session_id, e.session_pk),
    updated_session_id = COALESCE(p.updated_session_id, l.session_pk)
FROM earliest e
FULL OUTER JOIN latest l ON l.resource_id = e.resource_id
WHERE p.id = COALESCE(e.resource_id, l.resource_id)`,
		},
		{
			name: "epic summary sessions",
			sql: `
WITH earliest AS (
    SELECT DISTINCT ON (resource_id) resource_id, session_pk
    FROM resource_activity
    WHERE resource = 'epic' AND session_pk IS NOT NULL
    ORDER BY resource_id, CASE WHEN kind = 'created' THEN 0 ELSE 1 END, at ASC, id ASC
),
latest AS (
    SELECT DISTINCT ON (resource_id) resource_id, session_pk
    FROM resource_activity
    WHERE resource = 'epic' AND session_pk IS NOT NULL
    ORDER BY resource_id, at DESC, id DESC
)
UPDATE epic ep
SET
    created_session_id = COALESCE(ep.created_session_id, e.session_pk),
    updated_session_id = COALESCE(ep.updated_session_id, l.session_pk)
FROM earliest e
FULL OUTER JOIN latest l ON l.resource_id = e.resource_id
WHERE ep.id = COALESCE(e.resource_id, l.resource_id)`,
		},
		{
			name: "milestone summary sessions",
			sql: `
WITH earliest AS (
    SELECT DISTINCT ON (resource_id) resource_id, session_pk
    FROM resource_activity
    WHERE resource = 'milestone' AND session_pk IS NOT NULL
    ORDER BY resource_id, CASE WHEN kind = 'created' THEN 0 ELSE 1 END, at ASC, id ASC
),
latest AS (
    SELECT DISTINCT ON (resource_id) resource_id, session_pk
    FROM resource_activity
    WHERE resource = 'milestone' AND session_pk IS NOT NULL
    ORDER BY resource_id, at DESC, id DESC
)
UPDATE milestone m
SET
    created_session_id = COALESCE(m.created_session_id, e.session_pk),
    updated_session_id = COALESCE(m.updated_session_id, l.session_pk)
FROM earliest e
FULL OUTER JOIN latest l ON l.resource_id = e.resource_id
WHERE m.id = COALESCE(e.resource_id, l.resource_id)`,
		},
		{
			name: "spec_document summary sessions",
			sql: `
WITH spec_events AS (
    SELECT spec_document_id AS doc_id, session_pk, created_at AS at, 0 AS src_rank, id
    FROM spec_revision
    WHERE session_pk IS NOT NULL
    UNION ALL
    SELECT target_id AS doc_id, session_pk, at, 1 AS src_rank, id
    FROM document_activity
    WHERE target_type = 'spec' AND session_pk IS NOT NULL
),
earliest AS (
    SELECT DISTINCT ON (doc_id) doc_id, session_pk
    FROM spec_events
    ORDER BY doc_id, at ASC, src_rank ASC, id ASC
),
latest AS (
    SELECT DISTINCT ON (doc_id) doc_id, session_pk
    FROM spec_events
    ORDER BY doc_id, at DESC, src_rank DESC, id DESC
)
UPDATE spec_document d
SET
    created_session_id = COALESCE(d.created_session_id, e.session_pk),
    updated_session_id = COALESCE(d.updated_session_id, l.session_pk)
FROM earliest e
FULL OUTER JOIN latest l ON l.doc_id = e.doc_id
WHERE d.id = COALESCE(e.doc_id, l.doc_id)`,
		},
		{
			name: "record_document summary sessions",
			sql: `
WITH earliest AS (
    SELECT DISTINCT ON (target_id) target_id, session_pk
    FROM document_activity
    WHERE target_type = 'record' AND session_pk IS NOT NULL
    ORDER BY target_id, at ASC, id ASC
),
latest AS (
    SELECT DISTINCT ON (target_id) target_id, session_pk
    FROM document_activity
    WHERE target_type = 'record' AND session_pk IS NOT NULL
    ORDER BY target_id, at DESC, id DESC
)
UPDATE record_document d
SET
    created_session_id = COALESCE(d.created_session_id, e.session_pk),
    updated_session_id = COALESCE(d.updated_session_id, l.session_pk)
FROM earliest e
FULL OUTER JOIN latest l ON l.target_id = e.target_id
WHERE d.id = COALESCE(e.target_id, l.target_id)`,
		},
		{
			name: "issue summary sessions",
			sql: `
WITH earliest AS (
    SELECT DISTINCT ON (issue_id) issue_id, session_pk
    FROM activity
    WHERE session_pk IS NOT NULL
    ORDER BY issue_id, CASE WHEN kind = 'created' THEN 0 ELSE 1 END, at ASC, id ASC
),
latest AS (
    SELECT DISTINCT ON (issue_id) issue_id, session_pk
    FROM activity
    WHERE session_pk IS NOT NULL
    ORDER BY issue_id, at DESC, id DESC
),
latest_completed AS (
    SELECT DISTINCT ON (issue_id) issue_id, session_pk
    FROM activity
    WHERE session_pk IS NOT NULL
      AND changes IS NOT NULL
      AND (changes -> 'status' ->> 'to') IN ('done', 'review')
    ORDER BY issue_id, at DESC, id DESC
),
latest_status AS (
    SELECT DISTINCT ON (issue_id) issue_id, session_pk
    FROM activity
    WHERE session_pk IS NOT NULL
      AND changes IS NOT NULL
      AND changes ? 'status'
    ORDER BY issue_id, at DESC, id DESC
),
latest_verified AS (
    SELECT DISTINCT ON (issue_id) issue_id, session_pk
    FROM activity
    WHERE session_pk IS NOT NULL
      AND changes IS NOT NULL
      AND (changes -> 'verification_state' ->> 'to') = 'verified'
    ORDER BY issue_id, at DESC, id DESC
)
UPDATE issue i
SET
    created_session_id        = COALESCE(i.created_session_id, e.session_pk),
    updated_session_id        = COALESCE(i.updated_session_id, l.session_pk),
    last_worked_session_id    = COALESCE(i.last_worked_session_id, l.session_pk),
    completed_session_id      = CASE
                                    WHEN i.status IN ('done', 'review') THEN COALESCE(i.completed_session_id, c.session_pk)
                                    ELSE i.completed_session_id
                                END,
    status_changed_session_id = COALESCE(i.status_changed_session_id, st.session_pk),
    verified_session_id       = CASE
                                    WHEN i.verification_state = 'verified' THEN COALESCE(i.verified_session_id, v.session_pk)
                                    ELSE i.verified_session_id
                                END
FROM earliest e
FULL OUTER JOIN latest l ON l.issue_id = e.issue_id
LEFT JOIN latest_completed c ON c.issue_id = COALESCE(e.issue_id, l.issue_id)
LEFT JOIN latest_status st ON st.issue_id = COALESCE(e.issue_id, l.issue_id)
LEFT JOIN latest_verified v ON v.issue_id = COALESCE(e.issue_id, l.issue_id)
WHERE i.id = COALESCE(e.issue_id, l.issue_id)`,
		},
	}

	for _, step := range steps {
		if _, err := tx.Exec(ctx, step.sql); err != nil {
			return fmt.Errorf("backfill session attribution (%s): %w", step.name, err)
		}
	}
	return nil
}
