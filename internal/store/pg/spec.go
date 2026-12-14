package pg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/wsk0715/agent-board/internal/model"
)

const (
	maxDocTitleRunes     = 512
	maxDocKindRunes      = 64
	maxChangeSummaryLen  = 1024
	maxSourcePathRunes   = 512
	maxDocTags           = 64
	maxDocTagRunes       = 128
	maxConcurrentRetries = 2
)

func checkTextFieldUTF8AndNUL(s string) error {
	if !utf8.ValidString(s) {
		return model.ErrInvalidUTF8
	}
	if strings.IndexByte(s, 0) >= 0 {
		return model.ErrBinaryPayload
	}
	return nil
}

// UpsertSpec creates a mutable specification document or appends a new
// spec_revision, records document_activity, emits an event, and enqueues an
// ingest job. Concurrent first-write races on (project_id, slug) retry cleanly.
func (s *Store) UpsertSpec(ctx context.Context, tr Trace, projectKey, slug string, in UpsertSpecInput) (SpecWriteResult, error) {
	projectKey = model.NormalizeProjectKey(projectKey)
	if err := model.ValidateUTF8TextString(in.Content); err != nil {
		return SpecWriteResult{}, err
	}
	for _, fieldVal := range []string{slug, in.Title, in.Kind, in.ChangeSummary} {
		if err := checkTextFieldUTF8AndNUL(fieldVal); err != nil {
			return SpecWriteResult{}, err
		}
	}
	for _, t := range in.Tags {
		if err := checkTextFieldUTF8AndNUL(t); err != nil {
			return SpecWriteResult{}, err
		}
	}

	var verr model.ValidationError
	if !model.ValidSpecSlug(slug) {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field:   "slug",
			Reason:  "invalid_value",
			Message: "소문자, 숫자, '.', '_', '-'로 된 1~128자여야 합니다.",
		})
	}
	title := strings.TrimSpace(in.Title)
	if n := utf8.RuneCountInString(title); n < 1 || n > maxDocTitleRunes {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field:   "title",
			Reason:  "invalid_value",
			Message: fmt.Sprintf("1~%d자여야 합니다.", maxDocTitleRunes),
		})
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = "spec"
	} else if utf8.RuneCountInString(kind) > maxDocKindRunes {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field:   "kind",
			Reason:  "invalid_value",
			Message: fmt.Sprintf("%d자를 넘을 수 없습니다.", maxDocKindRunes),
		})
	}
	if utf8.RuneCountInString(in.ChangeSummary) > maxChangeSummaryLen {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field:   "change_summary",
			Reason:  "invalid_value",
			Message: fmt.Sprintf("%d자를 넘을 수 없습니다.", maxChangeSummaryLen),
		})
	}
	if len(in.Tags) > maxDocTags {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field:   "tags",
			Reason:  "invalid_value",
			Message: fmt.Sprintf("태그는 최대 %d개입니다.", maxDocTags),
		})
	} else {
		for i, tag := range in.Tags {
			if utf8.RuneCountInString(strings.TrimSpace(tag)) > maxDocTagRunes {
				verr.Fields = append(verr.Fields, model.FieldError{
					Field:   fmt.Sprintf("tags[%d]", i),
					Reason:  "invalid_value",
					Message: fmt.Sprintf("%d자를 넘을 수 없습니다.", maxDocTagRunes),
				})
			}
		}
	}
	if len(verr.Fields) > 0 {
		return SpecWriteResult{}, &verr
	}

	tags := normalizeTags(in.Tags)
	tagsJSON := marshalStringArray(tags)
	hash := sha256Hex(in.Content)
	sizeBytes := len(in.Content)

	var res SpecWriteResult
	var err error
	for attempt := 0; attempt < maxConcurrentRetries; attempt++ {
		err = s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
			proj, err := s.resolveScopeForWriteTx(ctx, tx, tr, projectKey)
			if err != nil {
				return err
			}
			if proj.Status != model.ProjectActive {
				return ErrProjectNotActive
			}
			now := s.now()
			sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
			if err != nil {
				return err
			}
			var docID int64
			var createdAt time.Time
			var createdBy string
			var createdSessionID *int64
			var archived bool
			var created bool
			var revNo int

			err = tx.QueryRow(ctx,
				`SELECT id, created_at, created_by, created_session_id, archived
				 FROM spec_document
				 WHERE project_id = $1 AND slug = $2
				 FOR UPDATE`,
				proj.ID, slug,
			).Scan(&docID, &createdAt, &createdBy, &createdSessionID, &archived)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				created = true
				createdAt = now
				createdBy = tr.Actor
				pkCopy := sessionPK
				createdSessionID = &pkCopy
				revNo = 1
				if err := tx.QueryRow(ctx,
					`INSERT INTO spec_document (project_id, slug, kind, title, tags, archived, created_at, created_by, updated_at, updated_by, created_session_id, updated_session_id)
					 VALUES ($1, $2, $3, $4, $5::jsonb, FALSE, $6, $7, $6, $7, $8, $8)
					 RETURNING id`,
					proj.ID, slug, kind, title, tagsJSON, now, tr.Actor, sessionPK,
				).Scan(&docID); err != nil {
					return err
				}
			case err != nil:
				return err
			default:
				var maxRev int
				if err := tx.QueryRow(ctx,
					`SELECT COALESCE(MAX(revision_no), 0) FROM spec_revision WHERE spec_document_id = $1`, docID,
				).Scan(&maxRev); err != nil {
					return err
				}
				revNo = maxRev + 1
			}

			var revID int64
			if err := tx.QueryRow(ctx,
				`INSERT INTO spec_revision (
					spec_document_id, revision_no, title, content, sha256, size_bytes,
					change_summary, created_at, created_by, session_id, client_host, session_pk, user_id
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
				RETURNING id`,
				docID, revNo, title, in.Content, hash, sizeBytes,
				in.ChangeSummary, now, tr.Actor, tr.SessionID, tr.ClientHost, sessionPK, userID,
			).Scan(&revID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx,
				`UPDATE spec_document
				 SET kind = $1, title = $2, tags = $3::jsonb, current_revision_id = $4, updated_at = $5, updated_by = $6, updated_session_id = $7
				 WHERE id = $8`,
				kind, title, tagsJSON, revID, now, tr.Actor, sessionPK, docID,
			); err != nil {
				return err
			}

			changes := map[string]model.Change{
				"revision_no": makeChange(nil, revNo),
				"sha256":      makeChange(nil, hash),
				"title":       makeChange(nil, title),
			}
			actID, err := insertDocumentActivityTx(ctx, tx, "spec", docID, tr, sessionPK, userID, now, changes)
			if err != nil {
				return err
			}
			evKind := model.EventSpecUpdated
			if created {
				evKind = model.EventSpecCreated
			}
			pk := proj.Key
			if err := emitEventTx(ctx, tx, events, now, &proj.ID, &pk, evKind, proj.Key+"/"+slug, tr.Actor, tr.SessionID, map[string]any{
				"activity_id": actID,
				"revision_no": revNo,
			}); err != nil {
				return err
			}
			jobID, err := enqueueIngestJobTx(ctx, tx, model.IngestSourceSpec, docID, hash)
			if err != nil {
				return err
			}
			updPK := sessionPK
			summaries, err := LoadSessionSummaries(ctx, tx, appendSessionID([]int64{updPK}, createdSessionID), now)
			if err != nil {
				return err
			}
			contentCopy := in.Content
			res = SpecWriteResult{
				Spec: model.SpecDocument{
					ID:                docID,
					Project:           proj.Key,
					Slug:              slug,
					Kind:              kind,
					Title:             title,
					Tags:              tags,
					CurrentRevisionID: &revID,
					CurrentRevisionNo: revNo,
					SHA256:            hash,
					SizeBytes:         sizeBytes,
					Content:           &contentCopy,
					Archived:          archived,
					CreatedAt:         model.NewTime(createdAt),
					CreatedBy:         createdBy,
					UpdatedAt:         model.NewTime(now),
					UpdatedBy:         tr.Actor,
					CreatedSession:    CloneSessionSummary(summaries, createdSessionID),
					UpdatedSession:    CloneSessionSummary(summaries, &updPK),
				},
				Created:      created,
				IngestJobID:  jobID,
				IngestStatus: model.IngestStatusPending,
			}
			return nil
		})
		if err == nil || !isUniqueViolation(err) {
			break
		}
	}
	return res, err
}

// GetSpec returns a spec document together with its current revision content.
func (s *Store) GetSpec(ctx context.Context, projectKey, slug string) (model.SpecDocument, error) {
	proj, err := resolveScopeForRead(ctx, s.pool, model.TraceFromContext(ctx), projectKey)
	if err != nil {
		return model.SpecDocument{}, err
	}
	projectKey = proj.Key
	var d model.SpecDocument
	var tagsRaw []byte
	var createdAt, updatedAt time.Time
	var content string
	var createdSessID, updatedSessID *int64
	err = s.pool.QueryRow(ctx,
		`SELECT d.id, p.key, d.slug, d.kind, d.title, d.tags,
		        d.current_revision_id, r.revision_no, r.sha256, r.size_bytes, r.content,
		        d.archived, d.created_at, d.created_by, d.updated_at, d.updated_by,
		        d.created_session_id, d.updated_session_id
		 FROM spec_document d
		 JOIN project p ON p.id = d.project_id
		 JOIN spec_revision r ON r.id = d.current_revision_id
		 WHERE p.key = $1 AND d.slug = $2`,
		projectKey, slug,
	).Scan(
		&d.ID, &d.Project, &d.Slug, &d.Kind, &d.Title, &tagsRaw,
		&d.CurrentRevisionID, &d.CurrentRevisionNo, &d.SHA256, &d.SizeBytes, &content,
		&d.Archived, &createdAt, &d.CreatedBy, &updatedAt, &d.UpdatedBy,
		&createdSessID, &updatedSessID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.SpecDocument{}, ErrNotFound
	}
	if err != nil {
		return model.SpecDocument{}, err
	}
	d.Tags = unmarshalStringArray(tagsRaw)
	d.Content = &content
	d.CreatedAt = model.NewTime(createdAt)
	d.UpdatedAt = model.NewTime(updatedAt)
	ids := appendSessionID(appendSessionID(nil, createdSessID), updatedSessID)
	summaries, err := LoadSessionSummaries(ctx, s.pool, ids, s.now())
	if err != nil {
		return model.SpecDocument{}, err
	}
	d.CreatedSession = CloneSessionSummary(summaries, createdSessID)
	d.UpdatedSession = CloneSessionSummary(summaries, updatedSessID)
	return d, nil
}

// ListSpecs returns spec summaries of a project matching filter and the total count before pagination.
func (s *Store) ListSpecs(ctx context.Context, projectKey string, filter SpecFilter) ([]model.SpecSummary, int, error) {
	proj, err := resolveScopeForRead(ctx, s.pool, model.TraceFromContext(ctx), projectKey)
	if err != nil {
		return nil, 0, err
	}
	projectKey = proj.Key
	args := []any{projectKey}
	cond := ` WHERE p.key = $1`
	if !filter.IncludeArchived {
		cond += ` AND NOT d.archived`
	}
	if len(filter.Kinds) > 0 {
		args = append(args, filter.Kinds)
		cond += fmt.Sprintf(` AND d.kind = ANY($%d)`, len(args))
	}
	fromClause := ` FROM spec_document d
	      JOIN project p ON p.id = d.project_id
	      JOIN spec_revision r ON r.id = d.current_revision_id`
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*)`+fromClause+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT d.id, p.key, d.slug, d.kind, d.title, d.tags,
	             r.revision_no, r.sha256, r.size_bytes,
	             d.archived, d.created_at, d.created_by, d.updated_at, d.updated_by,
	             d.created_session_id, d.updated_session_id` +
		fromClause + cond + ` ORDER BY d.updated_at DESC, d.id DESC`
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
	type specRow struct {
		summary          model.SpecSummary
		createdSessionID *int64
		updatedSessionID *int64
	}
	var scanned []specRow
	var sessIDs []int64
	for rows.Next() {
		var sr specRow
		var tagsRaw []byte
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&sr.summary.ID, &sr.summary.Project, &sr.summary.Slug, &sr.summary.Kind, &sr.summary.Title, &tagsRaw,
			&sr.summary.CurrentRevisionNo, &sr.summary.SHA256, &sr.summary.SizeBytes,
			&sr.summary.Archived, &createdAt, &sr.summary.CreatedBy, &updatedAt, &sr.summary.UpdatedBy,
			&sr.createdSessionID, &sr.updatedSessionID,
		); err != nil {
			rows.Close()
			return nil, 0, err
		}
		sr.summary.Tags = unmarshalStringArray(tagsRaw)
		sr.summary.CreatedAt = model.NewTime(createdAt)
		sr.summary.UpdatedAt = model.NewTime(updatedAt)
		sessIDs = appendSessionID(sessIDs, sr.createdSessionID)
		sessIDs = appendSessionID(sessIDs, sr.updatedSessionID)
		scanned = append(scanned, sr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	summaries, err := LoadSessionSummaries(ctx, s.pool, sessIDs, s.now())
	if err != nil {
		return nil, 0, err
	}
	items := make([]model.SpecSummary, len(scanned))
	for i := range scanned {
		it := scanned[i].summary
		it.CreatedSession = CloneSessionSummary(summaries, scanned[i].createdSessionID)
		it.UpdatedSession = CloneSessionSummary(summaries, scanned[i].updatedSessionID)
		items[i] = it
	}
	return items, total, nil
}

// ListSpecRevisions returns all append-only revisions of a spec newest first.
func (s *Store) ListSpecRevisions(ctx context.Context, projectKey, slug string) ([]model.SpecRevision, error) {
	proj, err := resolveScopeForRead(ctx, s.pool, model.TraceFromContext(ctx), projectKey)
	if err != nil {
		return nil, err
	}
	projectKey = proj.Key
	var docID int64
	err = s.pool.QueryRow(ctx,
		`SELECT d.id FROM spec_document d JOIN project p ON p.id = d.project_id WHERE p.key = $1 AND d.slug = $2`,
		projectKey, slug,
	).Scan(&docID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT id, spec_document_id, revision_no, title, content, sha256, size_bytes,
		        change_summary, created_at, created_by, session_id, client_host, user_id
		 FROM spec_revision
		 WHERE spec_document_id = $1
		 ORDER BY revision_no DESC`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []model.SpecRevision{}
	for rows.Next() {
		var r model.SpecRevision
		var createdAt time.Time
		if err := rows.Scan(
			&r.ID, &r.SpecDocumentID, &r.RevisionNo, &r.Title, &r.Content,
			&r.SHA256, &r.SizeBytes, &r.ChangeSummary,
			&createdAt, &r.CreatedBy, &r.SessionID, &r.ClientHost, &r.UserID,
		); err != nil {
			return nil, err
		}
		r.CreatedAt = model.NewTime(createdAt)
		items = append(items, r)
	}
	return items, rows.Err()
}

// SetSpecArchived updates the archive flag of a spec document.
func (s *Store) SetSpecArchived(ctx context.Context, tr Trace, projectKey, slug string, archived bool) (model.SpecDocument, error) {
	resolvedKey := model.NormalizeProjectKey(projectKey)
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		proj, err := s.resolveScopeForReadTx(ctx, tx, tr, projectKey)
		if err != nil {
			return err
		}
		resolvedKey = proj.Key
		var docID, projectID int64
		var projectStatus string
		var curArchived bool
		err = tx.QueryRow(ctx,
			`SELECT d.id, d.project_id, p.status, d.archived
			 FROM spec_document d JOIN project p ON p.id = d.project_id
			 WHERE p.key = $1 AND d.slug = $2 FOR UPDATE OF d`,
			resolvedKey, slug,
		).Scan(&docID, &projectID, &projectStatus, &curArchived)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if model.ProjectStatus(projectStatus) != model.ProjectActive {
			return ErrProjectNotActive
		}
		if curArchived == archived {
			return nil
		}
		now := s.now()
		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE spec_document SET archived = $1, updated_at = $2, updated_by = $3, updated_session_id = $4 WHERE id = $5`,
			archived, now, tr.Actor, sessionPK, docID,
		); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE rag_chunk SET archived = $1 WHERE source_type = 'spec' AND source_id = $2`,
			archived, docID,
		); err != nil {
			return err
		}
		actID, err := insertDocumentActivityTx(ctx, tx, "spec", docID, tr, sessionPK, userID, now, map[string]model.Change{
			"archived": makeChange(curArchived, archived),
		})
		if err != nil {
			return err
		}
		pk := resolvedKey
		return emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventSpecUpdated, resolvedKey+"/"+slug, tr.Actor, tr.SessionID, map[string]any{
			"activity_id": actID,
		})
	})
	if err != nil {
		return model.SpecDocument{}, err
	}
	return s.GetSpec(model.WithTrace(ctx, tr), resolvedKey, slug)
}
