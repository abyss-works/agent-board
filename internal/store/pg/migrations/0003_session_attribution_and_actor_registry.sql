-- Session attribution, surrogate session keys, actor registry lifecycle, and
-- historical backfill across state and history/collaboration tables.

-- =====================================================================
-- 1. actor registry columns and generic built-in agent seeds
-- =====================================================================
ALTER TABLE actor
    ADD COLUMN active     BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    ADD COLUMN updated_by TEXT REFERENCES actor(id);

UPDATE actor
SET updated_at = created_at;

INSERT INTO actor (id, kind, active)
VALUES
    ('system', 'agent', TRUE),
    ('claude', 'agent', TRUE),
    ('codex',  'agent', TRUE),
    ('gemini', 'agent', TRUE)
ON CONFLICT (id) DO NOTHING;

-- =====================================================================
-- 2. session surrogate key and user attribution
-- =====================================================================
ALTER TABLE session
    ADD COLUMN id      BIGINT GENERATED ALWAYS AS IDENTITY UNIQUE,
    ADD COLUMN user_id TEXT REFERENCES actor(id);

-- Pre-backfill orphan (actor_id, session_id) pairs observed in the 7 history
-- and collaboration tables before linking foreign keys.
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
ON CONFLICT (actor_id, session_id) DO NOTHING;

-- Backfill session.user_id for user-kind actors (agent sessions stay NULL when unknown).
UPDATE session s
SET user_id = a.id
FROM actor a
WHERE s.actor_id = a.id
  AND a.kind = 'user'
  AND s.user_id IS NULL;

-- =====================================================================
-- 3. History and collaboration tables (7 tables)
-- =====================================================================
ALTER TABLE activity
    ADD COLUMN session_pk BIGINT REFERENCES session(id),
    ADD COLUMN user_id    TEXT REFERENCES actor(id);

ALTER TABLE document_activity
    ADD COLUMN session_pk BIGINT REFERENCES session(id),
    ADD COLUMN user_id    TEXT REFERENCES actor(id);

ALTER TABLE resource_activity
    ADD COLUMN session_pk BIGINT REFERENCES session(id),
    ADD COLUMN user_id    TEXT REFERENCES actor(id);

ALTER TABLE spec_revision
    ADD COLUMN session_pk BIGINT REFERENCES session(id),
    ADD COLUMN user_id    TEXT REFERENCES actor(id);

ALTER TABLE message
    ADD COLUMN session_pk         BIGINT REFERENCES session(id),
    ADD COLUMN user_id            TEXT REFERENCES actor(id),
    ADD COLUMN deleted_session_pk BIGINT REFERENCES session(id),
    ADD COLUMN deleted_host       TEXT;

ALTER TABLE message_read
    ADD COLUMN session_pk BIGINT REFERENCES session(id),
    ADD COLUMN user_id    TEXT REFERENCES actor(id);

ALTER TABLE issue_claim
    ADD COLUMN session_pk  BIGINT REFERENCES session(id),
    ADD COLUMN user_id     TEXT REFERENCES actor(id),
    ADD COLUMN client_host TEXT;

-- Backfill session_pk and user_id across all 7 history/collaboration tables.
UPDATE activity t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.actor_id = s.actor_id
  AND t.session_id = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL));

UPDATE activity t
SET user_id = a.id
FROM actor a
WHERE t.actor_id = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL;

UPDATE document_activity t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.actor_id = s.actor_id
  AND t.session_id = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL));

UPDATE document_activity t
SET user_id = a.id
FROM actor a
WHERE t.actor_id = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL;

UPDATE resource_activity t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.actor_id = s.actor_id
  AND t.session_id = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL));

UPDATE resource_activity t
SET user_id = a.id
FROM actor a
WHERE t.actor_id = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL;

UPDATE spec_revision t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.created_by = s.actor_id
  AND t.session_id = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL));

UPDATE spec_revision t
SET user_id = a.id
FROM actor a
WHERE t.created_by = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL;

UPDATE message t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.created_by = s.actor_id
  AND t.created_session = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL));

UPDATE message t
SET user_id = a.id
FROM actor a
WHERE t.created_by = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL;

UPDATE message_read t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.read_by = s.actor_id
  AND t.read_session = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL));

UPDATE message_read t
SET user_id = a.id
FROM actor a
WHERE t.read_by = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL;

UPDATE issue_claim t
SET
    session_pk = s.id,
    user_id    = COALESCE(t.user_id, s.user_id)
FROM session s
WHERE t.actor_id = s.actor_id
  AND t.session_id = s.session_id
  AND (t.session_pk IS NULL OR (t.user_id IS NULL AND s.user_id IS NOT NULL));

UPDATE issue_claim t
SET user_id = a.id
FROM actor a
WHERE t.actor_id = a.id
  AND a.kind = 'user'
  AND t.user_id IS NULL;

-- =====================================================================
-- 4. State tables (6 tables) and graph_edge summary session FKs
-- =====================================================================
ALTER TABLE project
    ADD COLUMN created_session_id BIGINT REFERENCES session(id),
    ADD COLUMN updated_session_id BIGINT REFERENCES session(id);

ALTER TABLE epic
    ADD COLUMN created_session_id BIGINT REFERENCES session(id),
    ADD COLUMN updated_session_id BIGINT REFERENCES session(id);

ALTER TABLE milestone
    ADD COLUMN created_session_id BIGINT REFERENCES session(id),
    ADD COLUMN updated_session_id BIGINT REFERENCES session(id);

ALTER TABLE spec_document
    ADD COLUMN created_session_id BIGINT REFERENCES session(id),
    ADD COLUMN updated_session_id BIGINT REFERENCES session(id);

ALTER TABLE record_document
    ADD COLUMN created_session_id BIGINT REFERENCES session(id),
    ADD COLUMN updated_session_id BIGINT REFERENCES session(id);

ALTER TABLE issue
    ADD COLUMN created_session_id        BIGINT REFERENCES session(id),
    ADD COLUMN updated_session_id        BIGINT REFERENCES session(id),
    ADD COLUMN last_worked_session_id    BIGINT REFERENCES session(id),
    ADD COLUMN completed_session_id      BIGINT REFERENCES session(id),
    ADD COLUMN status_changed_session_id BIGINT REFERENCES session(id),
    ADD COLUMN verified_session_id       BIGINT REFERENCES session(id);

ALTER TABLE graph_edge
    ADD COLUMN created_by         TEXT REFERENCES actor(id),
    ADD COLUMN created_session_id BIGINT REFERENCES session(id),
    ADD COLUMN decided_session_id BIGINT REFERENCES session(id);

-- Reverse-backfill project summary session FKs from resource_activity.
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
WHERE p.id = COALESCE(e.resource_id, l.resource_id);

-- Reverse-backfill epic summary session FKs from resource_activity.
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
WHERE ep.id = COALESCE(e.resource_id, l.resource_id);

-- Reverse-backfill milestone summary session FKs from resource_activity.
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
WHERE m.id = COALESCE(e.resource_id, l.resource_id);

-- Reverse-backfill spec_document summary session FKs from spec_revision and document_activity.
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
WHERE d.id = COALESCE(e.doc_id, l.doc_id);

-- Reverse-backfill record_document summary session FKs from document_activity.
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
WHERE d.id = COALESCE(e.target_id, l.target_id);

-- Reverse-backfill issue summary session FKs from activity.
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
WHERE i.id = COALESCE(e.issue_id, l.issue_id);

-- =====================================================================
-- 5. Supporting indexes on new session and user FK columns
-- =====================================================================
CREATE INDEX idx_session_user
    ON session (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX idx_record_document_created_session
    ON record_document (created_session_id) WHERE created_session_id IS NOT NULL;
CREATE INDEX idx_issue_created_session
    ON issue (created_session_id) WHERE created_session_id IS NOT NULL;
CREATE INDEX idx_issue_last_worked_session
    ON issue (last_worked_session_id) WHERE last_worked_session_id IS NOT NULL;
CREATE INDEX idx_issue_completed_session
    ON issue (completed_session_id) WHERE completed_session_id IS NOT NULL;
CREATE INDEX idx_activity_session_pk
    ON activity (session_pk) WHERE session_pk IS NOT NULL;
CREATE INDEX idx_document_activity_session_pk
    ON document_activity (session_pk) WHERE session_pk IS NOT NULL;
CREATE INDEX idx_resource_activity_session_pk
    ON resource_activity (session_pk) WHERE session_pk IS NOT NULL;
CREATE INDEX idx_spec_revision_session_pk
    ON spec_revision (session_pk) WHERE session_pk IS NOT NULL;
CREATE INDEX idx_message_session_pk
    ON message (session_pk) WHERE session_pk IS NOT NULL;
CREATE INDEX idx_message_read_session_pk
    ON message_read (session_pk) WHERE session_pk IS NOT NULL;
CREATE INDEX idx_issue_claim_session_pk
    ON issue_claim (session_pk) WHERE session_pk IS NOT NULL;
