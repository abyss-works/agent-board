package pg

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/wsk0715/agent-board/internal/model"
)

var epicKeyRE = regexp.MustCompile(`^[A-Z][A-Z0-9-]{1,31}$`)

const epicCols = `e.id, p.key, e.key, e.title, e.description, e.status, e.source_issue_id, e.source_issue_key, e.closed_at, e.created_at, e.updated_at, e.created_by, e.updated_by, e.created_session_id, e.updated_session_id`

type epicRow struct {
	epic             model.Epic
	createdSessionID *int64
	updatedSessionID *int64
}

func scanEpicRow(row pgx.Row) (epicRow, error) {
	var r epicRow
	var status string
	var closedAt *time.Time
	var createdAt, updatedAt time.Time
	if err := row.Scan(
		&r.epic.ID, &r.epic.Project, &r.epic.Key, &r.epic.Title, &r.epic.Description, &status,
		&r.epic.SourceIssueID, &r.epic.SourceIssueKey, &closedAt,
		&createdAt, &updatedAt, &r.epic.CreatedBy, &r.epic.UpdatedBy,
		&r.createdSessionID, &r.updatedSessionID,
	); err != nil {
		return epicRow{}, err
	}
	r.epic.Status = model.EpicStatus(status)
	r.epic.ClosedAt = toModelTimePtr(closedAt)
	r.epic.CreatedAt = model.NewTime(createdAt)
	r.epic.UpdatedAt = model.NewTime(updatedAt)
	return r, nil
}

func hydrateEpicSessions(ctx context.Context, q Querier, rows []epicRow, now time.Time) ([]model.Epic, error) {
	ids := make([]int64, 0, len(rows)*2)
	for i := range rows {
		ids = appendSessionID(ids, rows[i].createdSessionID)
		ids = appendSessionID(ids, rows[i].updatedSessionID)
	}
	summaries, err := LoadSessionSummaries(ctx, q, ids, now)
	if err != nil {
		return nil, err
	}
	items := make([]model.Epic, len(rows))
	for i := range rows {
		e := rows[i].epic
		e.CreatedSession = CloneSessionSummary(summaries, rows[i].createdSessionID)
		e.UpdatedSession = CloneSessionSummary(summaries, rows[i].updatedSessionID)
		items[i] = e
	}
	return items, nil
}

// CreateEpic creates an epic under an active project. If Key is omitted, a
// sequential "<PROJECT>-EPIC-<N>" key is generated.
func (s *Store) CreateEpic(ctx context.Context, tr Trace, projectKey string, in CreateEpicInput) (model.Epic, error) {
	projectKey = model.NormalizeProjectKey(projectKey)
	if model.IsPersonalScopeAlias(projectKey) {
		return model.Epic{}, ErrProjectScopeRequired
	}
	title := strings.TrimSpace(in.Title)
	var verr model.ValidationError
	if n := utf8.RuneCountInString(title); n < 1 || n > model.MaxTitleRunes {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field:   "title",
			Reason:  "invalid_value",
			Message: fmt.Sprintf("1~%d자여야 합니다.", model.MaxTitleRunes),
		})
	}
	customKey := strings.ToUpper(strings.TrimSpace(in.Key))
	if customKey != "" && !epicKeyRE.MatchString(customKey) {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field:   "key",
			Reason:  "invalid_value",
			Message: "대문자로 시작하는 대문자·숫자·하이픈 2~32자여야 합니다.",
		})
	}
	if len(verr.Fields) > 0 {
		return model.Epic{}, &verr
	}
	var out model.Epic
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		proj, err := getProjectTx(ctx, tx, projectKey, true)
		if err != nil {
			return err
		}
		if proj.ScopeKind != model.ScopeProject {
			return ErrProjectScopeRequired
		}
		if proj.Status != model.ProjectActive {
			return ErrProjectNotActive
		}
		if in.SourceIssueID != nil {
			var issProjID int64
			err := tx.QueryRow(ctx, `SELECT project_id FROM issue WHERE id = $1`, *in.SourceIssueID).Scan(&issProjID)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && issProjID != proj.ID) {
				return violation("source_issue_id", "invalid_value", "같은 프로젝트에 존재하는 이슈여야 합니다.")
			}
			if err != nil {
				return err
			}
		}
		key := customKey
		if key == "" {
			var count int64
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM epic WHERE project_id = $1`, proj.ID).Scan(&count); err != nil {
				return err
			}
			for seq := count + 1; ; seq++ {
				cand := fmt.Sprintf("%s-EPIC-%d", proj.Key, seq)
				var exists bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM epic WHERE key = $1)`, cand).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					key = cand
					break
				}
			}
		}
		now := s.now()
		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}
		var id int64
		err = tx.QueryRow(ctx,
			`INSERT INTO epic (project_id, key, title, description, status, source_issue_id, source_issue_key, created_at, updated_at, created_by, updated_by, created_session_id, updated_session_id)
			 VALUES ($1, $2, $3, $4, 'open', $5, $6, $7, $7, $8, $8, $9, $9)
			 RETURNING id`,
			proj.ID, key, title, in.Description, in.SourceIssueID, in.SourceIssueKey, now, tr.Actor, sessionPK,
		).Scan(&id)
		if err != nil {
			if isUniqueViolation(err) {
				return ErrDuplicateKey
			}
			return err
		}
		er, err := scanEpicRow(tx.QueryRow(ctx,
			`SELECT `+epicCols+` FROM epic e JOIN project p ON p.id = e.project_id WHERE e.id = $1`, id))
		if err != nil {
			return err
		}
		e := er.epic
		changes := map[string]model.Change{
			"key":         makeChange(nil, e.Key),
			"title":       makeChange(nil, e.Title),
			"description": makeChange(nil, e.Description),
			"status":      makeChange(nil, e.Status),
		}
		actID, err := insertResourceActivityTx(ctx, tx, proj.ID, model.ResourceEpic, e.ID, model.ResourceCreated, tr, sessionPK, userID, now, changes)
		if err != nil {
			return err
		}
		pk := proj.Key
		if err := emitEventTx(ctx, tx, events, now, &proj.ID, &pk, model.EventEpicCreated, e.Key, tr.Actor, tr.SessionID, map[string]any{
			"activity_id": actID,
		}); err != nil {
			return err
		}
		hydrated, err := hydrateEpicSessions(ctx, tx, []epicRow{er}, now)
		if err != nil {
			return err
		}
		out = hydrated[0]
		return nil
	})
	return out, err
}

// GetEpic returns an epic by key.
func (s *Store) GetEpic(ctx context.Context, key string) (model.Epic, error) {
	key = strings.ToUpper(strings.TrimSpace(key))
	er, err := scanEpicRow(s.pool.QueryRow(ctx,
		`SELECT `+epicCols+` FROM epic e JOIN project p ON p.id = e.project_id WHERE e.key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Epic{}, ErrNotFound
	}
	if err != nil {
		return model.Epic{}, err
	}
	hydrated, err := hydrateEpicSessions(ctx, s.pool, []epicRow{er}, s.now())
	if err != nil {
		return model.Epic{}, err
	}
	return hydrated[0], nil
}

// ListEpics returns epics of a project matching filter and the total count before pagination.
func (s *Store) ListEpics(ctx context.Context, projectKey string, filter EpicFilter) ([]model.Epic, int, error) {
	projectKey = model.NormalizeProjectKey(projectKey)
	if _, err := s.GetProject(ctx, projectKey); err != nil {
		return nil, 0, err
	}
	args := []any{projectKey}
	cond := ` WHERE p.key = $1`
	if len(filter.Statuses) > 0 {
		vals := make([]string, len(filter.Statuses))
		for i, st := range filter.Statuses {
			vals[i] = string(st)
		}
		args = append(args, vals)
		cond += fmt.Sprintf(` AND e.status = ANY($%d)`, len(args))
	}
	var total int
	if err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM epic e JOIN project p ON p.id = e.project_id`+cond, args...,
	).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + epicCols + ` FROM epic e JOIN project p ON p.id = e.project_id` + cond + ` ORDER BY e.id ASC`
	if filter.Limit > 0 {
		args = append(args, filter.Limit)
		q += fmt.Sprintf(` LIMIT $%d`, len(args))
	}
	if filter.Offset > 0 {
		args = append(args, filter.Offset)
		q += fmt.Sprintf(` OFFSET $%d`, len(args))
	}
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var scanned []epicRow
	for rows.Next() {
		er, err := scanEpicRow(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		scanned = append(scanned, er)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	items, err := hydrateEpicSessions(ctx, s.pool, scanned, s.now())
	return items, total, err
}

// UpdateEpic applies a partial update to an epic.
func (s *Store) UpdateEpic(ctx context.Context, tr Trace, key string, patch EpicPatch) (model.Epic, error) {
	key = strings.ToUpper(strings.TrimSpace(key))
	var out model.Epic
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		var projectID int64
		var projectStatus string
		var cur model.Epic
		var status string
		var closedAt *time.Time
		var createdAt, updatedAt time.Time
		var createdSessID, updatedSessID *int64
		err := tx.QueryRow(ctx,
			`SELECT e.id, e.project_id, p.key, p.status, e.key, e.title, e.description, e.status,
			        e.source_issue_id, e.source_issue_key, e.closed_at, e.created_at, e.updated_at, e.created_by, e.updated_by,
			        e.created_session_id, e.updated_session_id
			 FROM epic e JOIN project p ON p.id = e.project_id
			 WHERE e.key = $1 FOR UPDATE OF e`, key,
		).Scan(
			&cur.ID, &projectID, &cur.Project, &projectStatus, &cur.Key, &cur.Title, &cur.Description, &status,
			&cur.SourceIssueID, &cur.SourceIssueKey, &closedAt, &createdAt, &updatedAt, &cur.CreatedBy, &cur.UpdatedBy,
			&createdSessID, &updatedSessID,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		cur.Status = model.EpicStatus(status)
		cur.ClosedAt = toModelTimePtr(closedAt)
		cur.CreatedAt = model.NewTime(createdAt)
		cur.UpdatedAt = model.NewTime(updatedAt)

		next := cur
		if patch.Title != nil {
			next.Title = strings.TrimSpace(*patch.Title)
		}
		if patch.Description != nil {
			next.Description = *patch.Description
		}
		if patch.Status != nil {
			next.Status = *patch.Status
		}
		if next.Title == cur.Title && next.Description == cur.Description && next.Status == cur.Status {
			hydrated, err := hydrateEpicSessions(ctx, tx, []epicRow{{epic: cur, createdSessionID: createdSessID, updatedSessionID: updatedSessID}}, s.now())
			if err != nil {
				return err
			}
			out = hydrated[0]
			return nil
		}
		if n := utf8.RuneCountInString(next.Title); n < 1 || n > model.MaxTitleRunes {
			return violation("title", "invalid_value", fmt.Sprintf("1~%d자여야 합니다.", model.MaxTitleRunes))
		}
		if _, ok := model.ParseEpicStatus(string(next.Status)); !ok {
			return violation("status", "invalid_value", "open, closed, deleted 중 하나여야 합니다.")
		}
		if model.ProjectStatus(projectStatus) != model.ProjectActive {
			return ErrProjectNotActive
		}
		now := s.now()
		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}
		nextClosed := closedAt
		switch {
		case next.Status == model.EpicOpen:
			nextClosed = nil
		case next.Status == model.EpicClosed && cur.Status != model.EpicClosed:
			nextClosed = &now
		}
		if _, err := tx.Exec(ctx,
			`UPDATE epic SET title = $1, description = $2, status = $3, closed_at = $4, updated_at = $5, updated_by = $6, updated_session_id = $7
			 WHERE id = $8`,
			next.Title, next.Description, string(next.Status), nextClosed, now, tr.Actor, sessionPK, cur.ID,
		); err != nil {
			return err
		}
		updatedRow, err := scanEpicRow(tx.QueryRow(ctx,
			`SELECT `+epicCols+` FROM epic e JOIN project p ON p.id = e.project_id WHERE e.id = $1`, cur.ID))
		if err != nil {
			return err
		}
		updated := updatedRow.epic
		changes := map[string]model.Change{}
		if cur.Title != updated.Title {
			changes["title"] = makeChange(cur.Title, updated.Title)
		}
		if cur.Description != updated.Description {
			changes["description"] = makeChange(cur.Description, updated.Description)
		}
		if cur.Status != updated.Status {
			changes["status"] = makeChange(cur.Status, updated.Status)
		}
		actID, err := insertResourceActivityTx(ctx, tx, projectID, model.ResourceEpic, cur.ID, model.ResourceUpdated, tr, sessionPK, userID, now, changes)
		if err != nil {
			return err
		}
		pk := cur.Project
		if err := emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventEpicUpdated, cur.Key, tr.Actor, tr.SessionID, map[string]any{
			"activity_id": actID,
		}); err != nil {
			return err
		}
		hydrated, err := hydrateEpicSessions(ctx, tx, []epicRow{updatedRow}, now)
		if err != nil {
			return err
		}
		out = hydrated[0]
		return nil
	})
	return out, err
}

// DeleteEpic marks an epic deleted.
func (s *Store) DeleteEpic(ctx context.Context, tr Trace, key string) (model.Epic, error) {
	deleted := model.EpicDeleted
	return s.UpdateEpic(ctx, tr, key, EpicPatch{Status: &deleted})
}
