package pg

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wsk0715/agent-board/internal/model"
)

const projectCols = `id, key, name, scope_kind, owner_user_id, status, created_at, updated_at, created_by, updated_by, created_session_id, updated_session_id`

type projectRow struct {
	project          model.Project
	createdSessionID *int64
	updatedSessionID *int64
}

func scanProjectRow(row pgx.Row) (projectRow, error) {
	var r projectRow
	var scopeKind, status string
	var ownerUserID *string
	var createdAt, updatedAt time.Time
	if err := row.Scan(
		&r.project.ID, &r.project.Key, &r.project.Name, &scopeKind, &ownerUserID, &status,
		&createdAt, &updatedAt, &r.project.CreatedBy, &r.project.UpdatedBy,
		&r.createdSessionID, &r.updatedSessionID,
	); err != nil {
		return projectRow{}, err
	}
	r.project.ScopeKind = model.ScopeKind(scopeKind)
	if ownerUserID != nil {
		r.project.OwnerUserID = *ownerUserID
	}
	r.project.Status = model.ProjectStatus(status)
	r.project.CreatedAt = model.NewTime(createdAt)
	r.project.UpdatedAt = model.NewTime(updatedAt)
	return r, nil
}

func hydrateProjectSessions(ctx context.Context, q Querier, rows []projectRow, now time.Time) ([]model.Project, error) {
	ids := make([]int64, 0, len(rows)*2)
	for i := range rows {
		ids = appendSessionID(ids, rows[i].createdSessionID)
		ids = appendSessionID(ids, rows[i].updatedSessionID)
	}
	summaries, err := LoadSessionSummaries(ctx, q, ids, now)
	if err != nil {
		return nil, err
	}
	items := make([]model.Project, len(rows))
	for i := range rows {
		p := rows[i].project
		p.CreatedSession = CloneSessionSummary(summaries, rows[i].createdSessionID)
		p.UpdatedSession = CloneSessionSummary(summaries, rows[i].updatedSessionID)
		items[i] = p
	}
	return items, nil
}

func getProjectRowTx(ctx context.Context, tx pgx.Tx, key string, forUpdate bool) (projectRow, error) {
	q := `SELECT ` + projectCols + ` FROM project WHERE key = $1`
	if forUpdate {
		q += ` FOR UPDATE`
	}
	r, err := scanProjectRow(tx.QueryRow(ctx, q, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return projectRow{}, ErrNotFound
	}
	return r, err
}

func getProjectTx(ctx context.Context, tx pgx.Tx, key string, forUpdate bool) (model.Project, error) {
	r, err := getProjectRowTx(ctx, tx, key, forUpdate)
	if err != nil {
		return model.Project{}, err
	}
	return r.project, nil
}

func requireExplicitPersonalUser(tr Trace) (string, error) {
	uid := strings.TrimSpace(tr.UserID)
	if !tr.UserIDExplicit || uid == "" {
		return "", violation("user", "required", "personal 스코프에는 명시적 --user 또는 X-User가 필요합니다.")
	}
	return uid, nil
}

// EnsurePersonalScopeTx idempotently ensures a personal knowledge base project
// exists for userID and returns it.
func (s *Store) EnsurePersonalScopeTx(ctx context.Context, tx pgx.Tx, tr Trace) (model.Project, error) {
	ownerID, err := requireExplicitPersonalUser(tr)
	if err != nil {
		return model.Project{}, err
	}
	r, err := scanProjectRow(tx.QueryRow(ctx,
		`SELECT `+projectCols+` FROM project WHERE scope_kind = 'personal' AND owner_user_id = $1`,
		ownerID,
	))
	if err == nil {
		return r.project, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return model.Project{}, err
	}

	if _, err := tx.Exec(ctx,
		`INSERT INTO actor (id, kind, active) VALUES ($1, 'user', TRUE) ON CONFLICT (id) DO NOTHING`,
		ownerID,
	); err != nil {
		return model.Project{}, err
	}
	actor := strings.TrimSpace(tr.Actor)
	if actor == "" {
		actor = ownerID
	} else if actor != ownerID {
		if _, err := tx.Exec(ctx,
			`INSERT INTO actor (id, kind, active) VALUES ($1, 'agent', TRUE) ON CONFLICT (id) DO NOTHING`,
			actor,
		); err != nil {
			return model.Project{}, err
		}
	}

	key := model.PersonalProjectKeyForUser(ownerID)
	name := "Personal (" + ownerID + ")"
	now := s.now()
	if _, err := tx.Exec(ctx,
		`INSERT INTO project (key, name, scope_kind, owner_user_id, status, next_number, created_at, updated_at, created_by, updated_by)
		 VALUES ($1, $2, 'personal', $3, 'active', 1, $4, $4, $5, $5)
		 ON CONFLICT DO NOTHING`,
		key, name, ownerID, now, actor,
	); err != nil {
		return model.Project{}, err
	}
	r, err = scanProjectRow(tx.QueryRow(ctx,
		`SELECT `+projectCols+` FROM project WHERE scope_kind = 'personal' AND owner_user_id = $1`,
		ownerID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Project{}, ErrNotFound
	}
	if err != nil {
		return model.Project{}, err
	}
	return r.project, nil
}

func resolveScopeForRead(ctx context.Context, q Querier, tr Trace, projectKey string) (model.Project, error) {
	projectKey = model.NormalizeProjectKey(projectKey)
	if model.IsPersonalScopeAlias(projectKey) {
		ownerID, err := requireExplicitPersonalUser(tr)
		if err != nil {
			return model.Project{}, err
		}
		r, err := scanProjectRow(q.QueryRow(ctx,
			`SELECT `+projectCols+` FROM project WHERE scope_kind = 'personal' AND owner_user_id = $1`,
			ownerID,
		))
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Project{}, ErrNotFound
		}
		if err != nil {
			return model.Project{}, err
		}
		return r.project, nil
	}
	r, err := scanProjectRow(q.QueryRow(ctx, `SELECT `+projectCols+` FROM project WHERE key = $1`, projectKey))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Project{}, ErrNotFound
	}
	if err != nil {
		return model.Project{}, err
	}
	return r.project, nil
}

func (s *Store) resolveScopeForReadTx(ctx context.Context, tx pgx.Tx, tr Trace, projectKey string) (model.Project, error) {
	return resolveScopeForRead(ctx, tx, tr, projectKey)
}

func (s *Store) resolveScopeForWriteTx(ctx context.Context, tx pgx.Tx, tr Trace, projectKey string) (model.Project, error) {
	projectKey = model.NormalizeProjectKey(projectKey)
	if model.IsPersonalScopeAlias(projectKey) {
		return s.EnsurePersonalScopeTx(ctx, tx, tr)
	}
	return getProjectTx(ctx, tx, projectKey, false)
}

// CreateProject creates a new project-scoped project.
func (s *Store) CreateProject(ctx context.Context, tr Trace, in CreateProjectInput) (model.Project, error) {
	key := model.NormalizeProjectKey(in.Key)
	if model.IsPersonalScopeAlias(key) {
		return model.Project{}, ErrPersonalScopeProtected
	}
	if err := model.ValidateProject(key, in.Name); err != nil {
		return model.Project{}, err
	}
	if key == model.GlobalProjectKey {
		return model.Project{}, ErrDuplicateKey
	}
	var out model.Project
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		now := s.now()
		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}
		pr, err := scanProjectRow(tx.QueryRow(ctx,
			`INSERT INTO project (key, name, scope_kind, status, next_number, created_at, updated_at, created_by, updated_by, created_session_id, updated_session_id)
			 VALUES ($1, $2, 'project', 'active', 1, $3, $3, $4, $4, $5, $5)
			 RETURNING `+projectCols,
			key, in.Name, now, tr.Actor, sessionPK,
		))
		if err != nil {
			if isUniqueViolation(err) {
				return ErrDuplicateKey
			}
			return err
		}
		p := pr.project
		changes := map[string]model.Change{
			"key":    makeChange(nil, p.Key),
			"name":   makeChange(nil, p.Name),
			"status": makeChange(nil, p.Status),
		}
		actID, err := insertResourceActivityTx(ctx, tx, p.ID, model.ResourceProject, p.ID, model.ResourceCreated, tr, sessionPK, userID, now, changes)
		if err != nil {
			return err
		}
		pk := p.Key
		if err := emitEventTx(ctx, tx, events, now, &p.ID, &pk, model.EventProjectCreated, p.Key, tr.Actor, tr.SessionID, map[string]any{
			"activity_id": actID,
		}); err != nil {
			return err
		}
		hydrated, err := hydrateProjectSessions(ctx, tx, []projectRow{pr}, now)
		if err != nil {
			return err
		}
		out = hydrated[0]
		return nil
	})
	return out, err
}

// GetProject returns a project by key (including the GLOBAL scope).
func (s *Store) GetProject(ctx context.Context, key string) (model.Project, error) {
	key = model.NormalizeProjectKey(key)
	pr, err := scanProjectRow(s.pool.QueryRow(ctx, `SELECT `+projectCols+` FROM project WHERE key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Project{}, ErrNotFound
	}
	if err != nil {
		return model.Project{}, err
	}
	hydrated, err := hydrateProjectSessions(ctx, s.pool, []projectRow{pr}, s.now())
	if err != nil {
		return model.Project{}, err
	}
	return hydrated[0], nil
}

// ListProjects returns projects matching statuses (all when empty), ordered by id.
func (s *Store) ListProjects(ctx context.Context, statuses []model.ProjectStatus) ([]model.Project, error) {
	var rows pgx.Rows
	var err error
	if len(statuses) == 0 {
		rows, err = s.pool.Query(ctx, `SELECT `+projectCols+` FROM project ORDER BY id ASC`)
	} else {
		vals := make([]string, len(statuses))
		for i, st := range statuses {
			vals[i] = string(st)
		}
		rows, err = s.pool.Query(ctx, `SELECT `+projectCols+` FROM project WHERE status = ANY($1) ORDER BY id ASC`, vals)
	}
	if err != nil {
		return nil, err
	}
	var scanned []projectRow
	for rows.Next() {
		pr, err := scanProjectRow(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		scanned = append(scanned, pr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return hydrateProjectSessions(ctx, s.pool, scanned, s.now())
}

// UpdateProject applies a partial update to a project.
func (s *Store) UpdateProject(ctx context.Context, tr Trace, key string, patch ProjectPatch) (model.Project, error) {
	key = model.NormalizeProjectKey(key)
	if model.IsPersonalScopeAlias(key) {
		return model.Project{}, ErrPersonalScopeProtected
	}
	var out model.Project
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		curRow, err := getProjectRowTx(ctx, tx, key, true)
		if err != nil {
			return err
		}
		cur := curRow.project
		if cur.ScopeKind == model.ScopePersonal {
			return ErrPersonalScopeProtected
		}
		next := cur
		if patch.Name != nil {
			next.Name = *patch.Name
		}
		if patch.Status != nil {
			next.Status = *patch.Status
		}
		if cur.ID == model.GlobalProjectID && next.Status == model.ProjectDeleted {
			return ErrGlobalProjectProtected
		}
		if next.Name == cur.Name && next.Status == cur.Status {
			hydrated, err := hydrateProjectSessions(ctx, tx, []projectRow{curRow}, s.now())
			if err != nil {
				return err
			}
			out = hydrated[0]
			return nil
		}
		var statusErr error
		if _, ok := model.ParseProjectStatus(string(next.Status)); !ok {
			statusErr = violation("status", "invalid_value", "active, archived, deleted 중 하나여야 합니다.")
		}
		if err := model.MergeValidation(model.ValidateProjectName(next.Name), statusErr); err != nil {
			return err
		}
		now := s.now()
		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}
		updatedRow, err := scanProjectRow(tx.QueryRow(ctx,
			`UPDATE project SET name = $1, status = $2, updated_at = $3, updated_by = $4, updated_session_id = $5
			 WHERE id = $6
			 RETURNING `+projectCols,
			next.Name, string(next.Status), now, tr.Actor, sessionPK, cur.ID,
		))
		if err != nil {
			return err
		}
		updated := updatedRow.project
		changes := map[string]model.Change{}
		if cur.Name != updated.Name {
			changes["name"] = makeChange(cur.Name, updated.Name)
		}
		if cur.Status != updated.Status {
			changes["status"] = makeChange(cur.Status, updated.Status)
		}
		actID, err := insertResourceActivityTx(ctx, tx, cur.ID, model.ResourceProject, cur.ID, model.ResourceUpdated, tr, sessionPK, userID, now, changes)
		if err != nil {
			return err
		}
		pk := cur.Key
		if err := emitEventTx(ctx, tx, events, now, &cur.ID, &pk, model.EventProjectUpdated, cur.Key, tr.Actor, tr.SessionID, map[string]any{
			"activity_id": actID,
		}); err != nil {
			return err
		}
		hydrated, err := hydrateProjectSessions(ctx, tx, []projectRow{updatedRow}, now)
		if err != nil {
			return err
		}
		out = hydrated[0]
		return nil
	})
	return out, err
}

// DeleteProject marks a project deleted. Deleting the GLOBAL or personal scope project is rejected.
func (s *Store) DeleteProject(ctx context.Context, tr Trace, key string) (model.Project, error) {
	key = model.NormalizeProjectKey(key)
	if key == model.GlobalProjectKey {
		return model.Project{}, ErrGlobalProjectProtected
	}
	if model.IsPersonalScopeAlias(key) {
		return model.Project{}, ErrPersonalScopeProtected
	}
	deleted := model.ProjectDeleted
	return s.UpdateProject(ctx, tr, key, ProjectPatch{Status: &deleted})
}
