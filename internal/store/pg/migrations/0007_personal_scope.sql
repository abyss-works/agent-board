-- 0007_personal_scope.sql
-- Purely additive migration: adds personal knowledge base scope support on project.
-- Does not UPDATE, DELETE, or DROP any existing rows.

ALTER TABLE project
    ADD COLUMN IF NOT EXISTS owner_user_id TEXT REFERENCES actor(id);

DO $$
DECLARE
    cname TEXT;
BEGIN
    FOR cname IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'project'::regclass
          AND contype = 'c'
          AND pg_get_constraintdef(oid) LIKE '%scope_kind%'
    LOOP
        EXECUTE format('ALTER TABLE project DROP CONSTRAINT %I', cname);
    END LOOP;
END $$;

ALTER TABLE project
    ADD CONSTRAINT project_scope_kind_check
        CHECK (scope_kind IN ('project', 'global', 'personal'));

CREATE UNIQUE INDEX IF NOT EXISTS idx_project_personal_owner
    ON project (owner_user_id)
    WHERE scope_kind = 'personal' AND owner_user_id IS NOT NULL;
