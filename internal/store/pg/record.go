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

// CreateRecord inserts an immutable record document. Re-submitting the same
// (project, name) with the same sha256 is idempotent (Created=false); a
// different sha256 returns *ImmutableError. Concurrent first writes retry cleanly.
func (s *Store) CreateRecord(ctx context.Context, tr Trace, projectKey string, in CreateRecordInput) (RecordWriteResult, error) {
	projectKey = model.NormalizeProjectKey(projectKey)
	if err := model.ValidateUTF8TextString(in.Content); err != nil {
		return RecordWriteResult{}, err
	}
	for _, fieldVal := range []string{in.Name, in.Kind, in.Title} {
		if err := checkTextFieldUTF8AndNUL(fieldVal); err != nil {
			return RecordWriteResult{}, err
		}
	}
	if in.SourcePath != nil {
		if err := checkTextFieldUTF8AndNUL(*in.SourcePath); err != nil {
			return RecordWriteResult{}, err
		}
	}
	for _, t := range in.Tags {
		if err := checkTextFieldUTF8AndNUL(t); err != nil {
			return RecordWriteResult{}, err
		}
	}

	name := strings.TrimSpace(in.Name)
	kind := strings.TrimSpace(in.Kind)
	if kind == "" && in.Imported {
		kind = string(model.DocumentOther)
	}
	var verr model.ValidationError
	if n := utf8.RuneCountInString(name); n < 1 || n > model.MaxRecordNameLen || !model.ValidDocumentPath(name) || name == "archive" || strings.HasSuffix(name, "/archive") {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field:   "name",
			Reason:  "invalid_value",
			Message: fmt.Sprintf("1~%d자의 유효한 상대 경로 이름이어야 하며 /archive로 끝날 수 없습니다.", model.MaxRecordNameLen),
		})
	}
	if kind == "" || utf8.RuneCountInString(kind) > maxDocKindRunes {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field:   "kind",
			Reason:  "invalid_value",
			Message: fmt.Sprintf("문서 종류(kind)는 1~%d자여야 합니다.", maxDocKindRunes),
		})
	}
	if utf8.RuneCountInString(in.Title) > maxDocTitleRunes {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field:   "title",
			Reason:  "invalid_value",
			Message: fmt.Sprintf("%d자를 넘을 수 없습니다.", maxDocTitleRunes),
		})
	}
	if in.SourcePath != nil && utf8.RuneCountInString(*in.SourcePath) > maxSourcePathRunes {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field:   "source_path",
			Reason:  "invalid_value",
			Message: fmt.Sprintf("%d자를 넘을 수 없습니다.", maxSourcePathRunes),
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
		return RecordWriteResult{}, &verr
	}

	tags := normalizeTags(in.Tags)
	tagsJSON := marshalStringArray(tags)
	hash := sha256Hex(in.Content)
	sizeBytes := len(in.Content)
	var recordedAt *time.Time
	if in.RecordedAt != nil {
		t := in.RecordedAt.Time()
		recordedAt = &t
	}

	var res RecordWriteResult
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

			// Check if a record with the same (project_id, name) already exists.
			var existing model.RecordDocument
			var exTagsRaw []byte
			var exRecordedAt *time.Time
			var exCreatedAt, exUpdatedAt time.Time
			var exContent string
			var exCreatedSessID, exUpdatedSessID *int64
			err = tx.QueryRow(ctx,
				`SELECT id, name, kind, recorded_at, title, tags, archived, imported, source_path,
				        sha256, size_bytes, content, created_at, created_by, updated_at, updated_by,
				        created_session_id, updated_session_id
				 FROM record_document
				 WHERE project_id = $1 AND name = $2
				 FOR UPDATE`,
				proj.ID, name,
			).Scan(
				&existing.ID, &existing.Name, &existing.Kind, &exRecordedAt, &existing.Title,
				&exTagsRaw, &existing.Archived, &existing.Imported, &existing.SourcePath,
				&existing.SHA256, &existing.SizeBytes, &exContent,
				&exCreatedAt, &existing.CreatedBy, &exUpdatedAt, &existing.UpdatedBy,
				&exCreatedSessID, &exUpdatedSessID,
			)
			if err == nil {
				if existing.SHA256 != hash {
					return &ImmutableError{Name: name, Field: "content", SHA256: existing.SHA256}
				}
				existing.Project = proj.Key
				existing.RecordedAt = toModelTimePtr(exRecordedAt)
				existing.Tags = unmarshalStringArray(exTagsRaw)
				existing.Content = &exContent
				existing.CreatedAt = model.NewTime(exCreatedAt)
				existing.UpdatedAt = model.NewTime(exUpdatedAt)
				summaries, err := LoadSessionSummaries(ctx, tx, appendSessionID(appendSessionID(nil, exCreatedSessID), exUpdatedSessID), s.now())
				if err != nil {
					return err
				}
				existing.CreatedSession = CloneSessionSummary(summaries, exCreatedSessID)
				existing.UpdatedSession = CloneSessionSummary(summaries, exUpdatedSessID)

				var latestJobID int64
				var latestStatus string
				jErr := tx.QueryRow(ctx,
					`SELECT id, status FROM ingest_job WHERE source_type = 'record' AND source_id = $1 ORDER BY id DESC LIMIT 1`,
					existing.ID,
				).Scan(&latestJobID, &latestStatus)
				if jErr != nil && !errors.Is(jErr, pgx.ErrNoRows) {
					return jErr
				}
				st := model.IngestStatusPending
				if latestStatus != "" {
					st = model.IngestStatus(latestStatus)
				}
				res = RecordWriteResult{
					Record:               existing,
					Created:              false,
					IngestJobID:          latestJobID,
					IngestStatus:         st,
					SupersedesCandidates: []SupersedesCandidate{},
				}
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}

			now := s.now()
			sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
			if err != nil {
				return err
			}
			var id int64
			if err := tx.QueryRow(ctx,
				`INSERT INTO record_document (
					project_id, name, kind, recorded_at, title, tags, archived, imported,
					source_path, sha256, size_bytes, content, created_at, created_by, updated_at, updated_by,
					created_session_id, updated_session_id
				) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, $10, $11, $12, $13, $14, $13, $14, $15, $15)
				RETURNING id`,
				proj.ID, name, kind, recordedAt, in.Title, tagsJSON, in.Archived, in.Imported,
				in.SourcePath, hash, sizeBytes, in.Content, now, tr.Actor, sessionPK,
			).Scan(&id); err != nil {
				return err
			}
			self := docSelf{id: id, projectID: proj.ID, projectKey: proj.Key, name: name}
			if err := syncRecordFrontmatterEdgesTx(ctx, tx, self, tr, sessionPK, in.Content); err != nil {
				return err
			}
			if err := s.reresolveRelations(ctx, tx, events, tr, sessionPK, userID, now, self); err != nil {
				return err
			}
			actID, err := insertDocumentActivityTx(ctx, tx, "record", id, tr, sessionPK, userID, now, map[string]model.Change{
				"name":   makeChange(nil, name),
				"sha256": makeChange(nil, hash),
			})
			if err != nil {
				return err
			}
			pk := proj.Key
			if err := emitEventTx(ctx, tx, events, now, &proj.ID, &pk, model.EventRecordCreated, proj.Key+"/"+name, tr.Actor, tr.SessionID, map[string]any{
				"activity_id": actID,
			}); err != nil {
				return err
			}
			jobID, err := enqueueIngestJobTx(ctx, tx, model.IngestSourceRecord, id, hash)
			if err != nil {
				return err
			}
			sessID := sessionPK
			summaries, err := LoadSessionSummaries(ctx, tx, []int64{sessID}, now)
			if err != nil {
				return err
			}
			contentCopy := in.Content
			res = RecordWriteResult{
				Record: model.RecordDocument{
					ID:             id,
					Project:        proj.Key,
					Name:           name,
					Kind:           kind,
					RecordedAt:     in.RecordedAt,
					Title:          in.Title,
					Tags:           tags,
					Archived:       in.Archived,
					Imported:       in.Imported,
					SourcePath:     in.SourcePath,
					SHA256:         hash,
					SizeBytes:      sizeBytes,
					Content:        &contentCopy,
					CreatedAt:      model.NewTime(now),
					CreatedBy:      tr.Actor,
					UpdatedAt:      model.NewTime(now),
					UpdatedBy:      tr.Actor,
					CreatedSession: CloneSessionSummary(summaries, &sessID),
					UpdatedSession: CloneSessionSummary(summaries, &sessID),
				},
				Created:              true,
				IngestJobID:          jobID,
				IngestStatus:         model.IngestStatusPending,
				SupersedesCandidates: []SupersedesCandidate{},
			}
			return nil
		})
		if err == nil || !isUniqueViolation(err) {
			break
		}
	}
	return res, err
}

// GetRecord returns an immutable record document with its content.
func (s *Store) GetRecord(ctx context.Context, projectKey, name string) (model.RecordDocument, error) {
	proj, err := resolveScopeForRead(ctx, s.pool, model.TraceFromContext(ctx), projectKey)
	if err != nil {
		return model.RecordDocument{}, err
	}
	projectKey = proj.Key
	var d model.RecordDocument
	var tagsRaw []byte
	var recordedAt *time.Time
	var createdAt, updatedAt time.Time
	var content string
	var createdSessID, updatedSessID *int64
	err = s.pool.QueryRow(ctx,
		`SELECT r.id, p.key, r.name, r.kind, r.recorded_at, r.title, r.tags,
		        r.archived, r.imported, r.source_path, r.sha256, r.size_bytes, r.content,
		        r.created_at, r.created_by, r.updated_at, r.updated_by,
		        r.created_session_id, r.updated_session_id
		 FROM record_document r
		 JOIN project p ON p.id = r.project_id
		 WHERE p.key = $1 AND r.name = $2`,
		projectKey, name,
	).Scan(
		&d.ID, &d.Project, &d.Name, &d.Kind, &recordedAt, &d.Title, &tagsRaw,
		&d.Archived, &d.Imported, &d.SourcePath, &d.SHA256, &d.SizeBytes, &content,
		&createdAt, &d.CreatedBy, &updatedAt, &d.UpdatedBy,
		&createdSessID, &updatedSessID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.RecordDocument{}, ErrNotFound
	}
	if err != nil {
		return model.RecordDocument{}, err
	}
	d.RecordedAt = toModelTimePtr(recordedAt)
	d.Tags = unmarshalStringArray(tagsRaw)
	d.Content = &content
	d.CreatedAt = model.NewTime(createdAt)
	d.UpdatedAt = model.NewTime(updatedAt)
	summaries, err := LoadSessionSummaries(ctx, s.pool, appendSessionID(appendSessionID(nil, createdSessID), updatedSessID), s.now())
	if err != nil {
		return model.RecordDocument{}, err
	}
	d.CreatedSession = CloneSessionSummary(summaries, createdSessID)
	d.UpdatedSession = CloneSessionSummary(summaries, updatedSessID)
	return d, nil
}

// ListRecords returns record summaries of a project matching filter and the total count before pagination.
func (s *Store) ListRecords(ctx context.Context, projectKey string, filter RecordFilter) ([]model.RecordSummary, int, error) {
	proj, err := resolveScopeForRead(ctx, s.pool, model.TraceFromContext(ctx), projectKey)
	if err != nil {
		return nil, 0, err
	}
	projectKey = proj.Key
	args := []any{projectKey}
	cond := ` WHERE p.key = $1`
	if !filter.IncludeArchived {
		cond += ` AND NOT r.archived`
	}
	if len(filter.Kinds) > 0 {
		args = append(args, filter.Kinds)
		cond += fmt.Sprintf(` AND r.kind = ANY($%d)`, len(args))
	}
	if sessID := strings.TrimSpace(filter.SessionID); sessID != "" {
		args = append(args, sessID)
		sessArg := fmt.Sprintf("$%d", len(args))
		if sessActor := strings.TrimSpace(filter.SessionActor); sessActor != "" {
			args = append(args, sessActor)
			actorArg := fmt.Sprintf("$%d", len(args))
			cond += fmt.Sprintf(` AND (
				EXISTS (SELECT 1 FROM session fs WHERE fs.id IN (r.created_session_id, r.updated_session_id) AND fs.actor_id = %s AND fs.session_id = %s)
				OR EXISTS (SELECT 1 FROM document_activity da WHERE da.target_type = 'record' AND da.target_id = r.id AND da.actor_id = %s AND da.session_id = %s)
			)`, actorArg, sessArg, actorArg, sessArg)
		} else {
			cond += fmt.Sprintf(` AND (
				EXISTS (SELECT 1 FROM session fs WHERE fs.id IN (r.created_session_id, r.updated_session_id) AND fs.session_id = %s)
				OR EXISTS (SELECT 1 FROM document_activity da WHERE da.target_type = 'record' AND da.target_id = r.id AND da.session_id = %s)
			)`, sessArg, sessArg)
		}
	}
	fromClause := ` FROM record_document r JOIN project p ON p.id = r.project_id`
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*)`+fromClause+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT r.id, p.key, r.name, r.kind, r.recorded_at, r.title, r.tags,
	             r.archived, r.imported, r.source_path, r.sha256, r.size_bytes,
	             r.created_at, r.created_by, r.updated_at, r.updated_by,
	             r.created_session_id, r.updated_session_id` +
		fromClause + cond + ` ORDER BY r.created_at DESC, r.id DESC`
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
	type recordRow struct {
		summary          model.RecordSummary
		createdSessionID *int64
		updatedSessionID *int64
	}
	var scanned []recordRow
	var sessIDs []int64
	for rows.Next() {
		var rr recordRow
		var tagsRaw []byte
		var recordedAt *time.Time
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&rr.summary.ID, &rr.summary.Project, &rr.summary.Name, &rr.summary.Kind, &recordedAt, &rr.summary.Title, &tagsRaw,
			&rr.summary.Archived, &rr.summary.Imported, &rr.summary.SourcePath, &rr.summary.SHA256, &rr.summary.SizeBytes,
			&createdAt, &rr.summary.CreatedBy, &updatedAt, &rr.summary.UpdatedBy,
			&rr.createdSessionID, &rr.updatedSessionID,
		); err != nil {
			rows.Close()
			return nil, 0, err
		}
		rr.summary.RecordedAt = toModelTimePtr(recordedAt)
		rr.summary.Tags = unmarshalStringArray(tagsRaw)
		rr.summary.CreatedAt = model.NewTime(createdAt)
		rr.summary.UpdatedAt = model.NewTime(updatedAt)
		sessIDs = appendSessionID(sessIDs, rr.createdSessionID)
		sessIDs = appendSessionID(sessIDs, rr.updatedSessionID)
		scanned = append(scanned, rr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	summaries, err := LoadSessionSummaries(ctx, s.pool, sessIDs, s.now())
	if err != nil {
		return nil, 0, err
	}
	items := make([]model.RecordSummary, len(scanned))
	for i := range scanned {
		it := scanned[i].summary
		it.CreatedSession = CloneSessionSummary(summaries, scanned[i].createdSessionID)
		it.UpdatedSession = CloneSessionSummary(summaries, scanned[i].updatedSessionID)
		items[i] = it
	}
	return items, total, nil
}

// SetRecordArchived toggles the archive flag of an immutable record document.
func (s *Store) SetRecordArchived(ctx context.Context, tr Trace, projectKey, name string, archived bool) (model.RecordDocument, error) {
	resolvedKey := model.NormalizeProjectKey(projectKey)
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		proj, err := s.resolveScopeForReadTx(ctx, tx, tr, projectKey)
		if err != nil {
			return err
		}
		resolvedKey = proj.Key
		var recID, projectID int64
		var projectStatus string
		var curArchived bool
		err = tx.QueryRow(ctx,
			`SELECT r.id, r.project_id, p.status, r.archived
			 FROM record_document r JOIN project p ON p.id = r.project_id
			 WHERE p.key = $1 AND r.name = $2 FOR UPDATE OF r`,
			resolvedKey, name,
		).Scan(&recID, &projectID, &projectStatus, &curArchived)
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
			`UPDATE record_document SET archived = $1, updated_at = $2, updated_by = $3, updated_session_id = $4 WHERE id = $5`,
			archived, now, tr.Actor, sessionPK, recID,
		); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE rag_chunk SET archived = $1 WHERE source_type = 'record' AND source_id = $2`,
			archived, recID,
		); err != nil {
			return err
		}
		actID, err := insertDocumentActivityTx(ctx, tx, "record", recID, tr, sessionPK, userID, now, map[string]model.Change{
			"archived": makeChange(curArchived, archived),
		})
		if err != nil {
			return err
		}
		pk := resolvedKey
		return emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventRecordUpdated, resolvedKey+"/"+name, tr.Actor, tr.SessionID, map[string]any{
			"activity_id": actID,
		})
	})
	if err != nil {
		return model.RecordDocument{}, err
	}
	return s.GetRecord(model.WithTrace(ctx, tr), resolvedKey, name)
}

type frontmatterRelationRef struct {
	kind   model.RelationKind
	target string
}

// extractFrontmatterRelationRefs parses supersedes, related, and issue/issues
// relations from optional YAML frontmatter at the start of content. Plain
// markdown without frontmatter returns nil.
func extractFrontmatterRelationRefs(content string) []frontmatterRelationRef {
	fm, ok := model.ParseFrontMatter(content)
	if !ok {
		return nil
	}
	var out []frontmatterRelationRef
	seen := make(map[frontmatterRelationRef]bool)
	for _, list := range []struct {
		kind  model.RelationKind
		items []string
	}{
		{model.RelSupersedes, fm.Supersedes},
		{model.RelRelated, fm.Related},
		{model.RelAbout, fm.Issues},
	} {
		for _, raw := range list.items {
			target := strings.TrimSpace(raw)
			if target == "" || model.IsPlaceholder(target) {
				continue
			}
			if list.kind == model.RelAbout {
				target = strings.ToUpper(target)
			}
			ref := frontmatterRelationRef{kind: list.kind, target: target}
			if seen[ref] {
				continue
			}
			seen[ref] = true
			out = append(out, ref)
		}
	}
	return out
}

// syncRecordFrontmatterEdgesTx creates confirmed explicit graph_edge rows for
// frontmatter relations whose targets already exist. Unresolved targets,
// self-references, and supersedes cycles are skipped so record creation never
// fails on optional frontmatter links.
func syncRecordFrontmatterEdgesTx(ctx context.Context, tx pgx.Tx, self docSelf, tr Trace, sessionPK int64, content string) error {
	refs := extractFrontmatterRelationRefs(content)
	if len(refs) == 0 {
		return nil
	}
	seenResolved := make(map[[2]string]bool, len(refs))
	for _, ref := range refs {
		t, err := resolveTarget(ctx, tx, self, ref.kind, ref.target)
		if err != nil {
			return err
		}
		if !t.resolved() {
			continue
		}
		if ref.kind != model.RelAbout && self.refersToSelf(ref.target, t) {
			continue
		}
		key := [2]string{string(ref.kind), t.display}
		if seenResolved[key] {
			continue
		}
		seenResolved[key] = true
		if ref.kind == model.RelSupersedes && t.docID != 0 {
			cycle, err := supersedesReaches(ctx, tx, t.docID, self.id)
			if err != nil {
				return err
			}
			if cycle {
				continue
			}
		}
		if err := insertRelation(ctx, tx, self.projectID, self.id, tr.Actor, sessionPK, t); err != nil {
			return err
		}
	}
	return nil
}
