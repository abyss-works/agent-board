package pg

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wsk0715/agent-board/internal/model"
)

const workSpanCols = `ws.id, i.key, ws.actor_id, ws.session_id, ws.user_id, ws.client_host,
	ws.model, ws.claim_id, ws.parent_span_id, ws.started_at, ws.ended_at, ws.outcome, ws.summary`

func scanWorkSpan(row pgx.Row, extra ...any) (model.WorkSpan, error) {
	var (
		sp        model.WorkSpan
		startedAt time.Time
		endedAt   *time.Time
	)
	dest := []any{
		&sp.ID, &sp.Issue, &sp.Actor, &sp.SessionID, &sp.UserID, &sp.ClientHost,
		&sp.Model, &sp.ClaimID, &sp.ParentSpanID, &startedAt, &endedAt, &sp.Outcome, &sp.Summary,
	}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return model.WorkSpan{}, err
	}
	sp.StartedAt = model.NewTime(startedAt)
	sp.EndedAt = toModelTimePtr(endedAt)
	sp.Active = endedAt == nil
	return sp, nil
}

func hydrateWorkSpanGitRanges(ctx context.Context, q pgQuerier, spans []*model.WorkSpan) error {
	if len(spans) == 0 {
		return nil
	}
	spanIDs := make([]int64, len(spans))
	spanByID := make(map[int64]*model.WorkSpan, len(spans))
	for i, sp := range spans {
		spanIDs[i] = sp.ID
		spanByID[sp.ID] = sp
	}

	rRows, err := q.Query(ctx,
		`SELECT id, span_id, kind, repo_id, branch, base_sha, head_sha, integration_sha, commit_count, recorded_at
		 FROM work_span_git_range
		 WHERE span_id = ANY($1)
		 ORDER BY span_id ASC, id ASC`, spanIDs)
	if err != nil {
		return err
	}
	var ranges []model.WorkSpanGitRange
	var rangeIDs []int64
	for rRows.Next() {
		var r model.WorkSpanGitRange
		var recAt time.Time
		if err := rRows.Scan(
			&r.ID, &r.SpanID, &r.Kind, &r.RepoID, &r.Branch,
			&r.BaseSHA, &r.HeadSHA, &r.IntegrationSHA, &r.CommitCount, &recAt,
		); err != nil {
			rRows.Close()
			return err
		}
		r.RecordedAt = model.NewTime(recAt)
		ranges = append(ranges, r)
		rangeIDs = append(rangeIDs, r.ID)
	}
	rRows.Close()
	if err := rRows.Err(); err != nil {
		return err
	}
	if len(ranges) == 0 {
		return nil
	}

	commitsByRange := make(map[int64][]model.WorkSpanGitCommit, len(ranges))
	cRows, err := q.Query(ctx,
		`SELECT id, range_id, seq, sha, subject, files_changed, committed_at
		 FROM work_span_git_commit
		 WHERE range_id = ANY($1)
		 ORDER BY range_id ASC, seq ASC`, rangeIDs)
	if err != nil {
		return err
	}
	for cRows.Next() {
		var c model.WorkSpanGitCommit
		var committedAt *time.Time
		if err := cRows.Scan(&c.ID, &c.RangeID, &c.Seq, &c.SHA, &c.Subject, &c.FilesChanged, &committedAt); err != nil {
			cRows.Close()
			return err
		}
		c.CommittedAt = toModelTimePtr(committedAt)
		commitsByRange[c.RangeID] = append(commitsByRange[c.RangeID], c)
	}
	cRows.Close()
	if err := cRows.Err(); err != nil {
		return err
	}

	for i := range ranges {
		ranges[i].Commits = commitsByRange[ranges[i].ID]
		if sp := spanByID[ranges[i].SpanID]; sp != nil {
			sp.GitRanges = append(sp.GitRanges, ranges[i])
		}
	}
	return nil
}

func resolveSpanModel(bodyModel *string, traceModel string) (*string, error) {
	if bodyModel != nil {
		cleaned, msg, ok := model.CleanSpanModel(*bodyModel)
		if !ok {
			return nil, violation("model", "invalid_format", msg)
		}
		return &cleaned, nil
	}
	if strings.TrimSpace(traceModel) != "" {
		cleaned, msg, ok := model.CleanSpanModel(traceModel)
		if !ok {
			return nil, violation("model", "invalid_format", msg)
		}
		return &cleaned, nil
	}
	return nil, nil
}

func spanOutcomeForClaimOutcome(claimOutcome string) string {
	switch claimOutcome {
	case model.ClaimOutcomeDone:
		return model.SpanOutcomeCompleted
	case model.ClaimOutcomeAbandoned:
		return model.SpanOutcomeAbandoned
	case model.ClaimOutcomeExpired:
		return model.SpanOutcomeExpired
	case model.ClaimOutcomeTakenOver:
		return model.SpanOutcomeTakenOver
	default:
		return model.SpanOutcomeAbandoned
	}
}

// ensureClaimWorkSpanTx links an existing open work_span for (issueID, sessionPK)
// to claimID or opens a new work_span linked to claimID inside the active claim transaction.
func ensureClaimWorkSpanTx(
	ctx context.Context, tx pgx.Tx, events *[]model.Event,
	projectID int64, projectKey string, issueID int64, issueKey string, claimID int64,
	tr Trace, sessionPK int64, userID *string, now time.Time,
) error {
	var modelPtr *string
	if strings.TrimSpace(tr.Model) != "" {
		if cleaned, _, ok := model.CleanSpanModel(tr.Model); ok {
			modelPtr = &cleaned
		}
	}
	var openID int64
	err := tx.QueryRow(ctx,
		`SELECT id FROM work_span
		 WHERE issue_id = $1 AND session_pk = $2 AND ended_at IS NULL
		 FOR UPDATE`,
		issueID, sessionPK,
	).Scan(&openID)
	if err == nil {
		_, err = tx.Exec(ctx,
			`UPDATE work_span
			 SET claim_id = $1, model = COALESCE(model, $2)
			 WHERE id = $3`,
			claimID, modelPtr, openID,
		)
		return err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	host := strings.TrimSpace(tr.ClientHost)
	if host == "" {
		host = "unknown"
	}
	var spanID int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO work_span (
			issue_id, session_pk, actor_id, session_id, user_id, client_host,
			model, claim_id, started_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id`,
		issueID, sessionPK, tr.Actor, tr.SessionID, userID, host,
		modelPtr, claimID, now,
	).Scan(&spanID); err != nil {
		return err
	}
	pk := projectKey
	return emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventSpanStarted, issueKey, tr.Actor, tr.SessionID, map[string]any{
		"span_id":  spanID,
		"claim_id": claimID,
	})
}

// closeClaimWorkSpanTx closes any open work_span linked to claimID when the claim
// is released. Independent parallel spans (claim_id IS NULL) are untouched.
func closeClaimWorkSpanTx(
	ctx context.Context, tx pgx.Tx, events *[]model.Event,
	projectID int64, projectKey string, issueKey string, claimID int64,
	tr Trace, now time.Time, claimOutcome string,
) error {
	spanOutcome := spanOutcomeForClaimOutcome(claimOutcome)
	rows, err := tx.Query(ctx,
		`UPDATE work_span
		 SET ended_at = $1, outcome = $2
		 WHERE claim_id = $3 AND ended_at IS NULL
		 RETURNING id`,
		now, spanOutcome, claimID,
	)
	if err != nil {
		return err
	}
	var closedIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		closedIDs = append(closedIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	pk := projectKey
	for _, spanID := range closedIDs {
		if err := emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventSpanEnded, issueKey, tr.Actor, tr.SessionID, map[string]any{
			"span_id":  spanID,
			"claim_id": claimID,
			"outcome":  spanOutcome,
		}); err != nil {
			return err
		}
	}
	return nil
}

// StartWorkSpan starts a new work span for the calling session on issueKey.
// Returns ErrSpanAlreadyOpen if the same (issue, session) already has an open span.
func (s *Store) StartWorkSpan(ctx context.Context, tr Trace, issueKey string, in StartWorkSpanInput) (model.WorkSpan, error) {
	verr := &model.ValidationError{}
	modelPtr, err := resolveSpanModel(in.Model, tr.Model)
	if err != nil {
		var ve *model.ValidationError
		if errors.As(err, &ve) {
			verr.Fields = append(verr.Fields, ve.Fields...)
		} else {
			return model.WorkSpan{}, err
		}
	}
	var summaryPtr *string
	if in.Summary != nil {
		cleaned, msg, ok := model.CleanSpanSummary(*in.Summary)
		if !ok {
			verr.Fields = append(verr.Fields, model.FieldError{Field: "summary", Reason: "invalid_format", Message: msg})
		} else {
			summaryPtr = &cleaned
		}
	}
	if in.ParentSpanID != nil && *in.ParentSpanID < 1 {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field: "parent_span_id", Reason: "invalid_format", Message: "1 이상의 정수여야 합니다.",
		})
	}
	if len(verr.Fields) > 0 {
		return model.WorkSpan{}, verr
	}

	var spanID int64
	err = s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		var issueID, projectID int64
		var projectKey, projectStatus string
		err := tx.QueryRow(ctx,
			`SELECT i.id, i.project_id, p.key, p.status
			 FROM issue i JOIN project p ON p.id = i.project_id
			 WHERE i.key = $1 FOR UPDATE OF i`, issueKey,
		).Scan(&issueID, &projectID, &projectKey, &projectStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if model.ProjectStatus(projectStatus) != model.ProjectActive {
			return ErrProjectNotActive
		}
		if in.ParentSpanID != nil {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_span WHERE id = $1)`, *in.ParentSpanID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return &RefError{Field: "parent_span_id", Key: fmt.Sprintf("%d", *in.ParentSpanID)}
			}
		}

		now := s.now()
		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}

		var existingID int64
		err = tx.QueryRow(ctx,
			`SELECT id FROM work_span WHERE issue_id = $1 AND session_pk = $2 AND ended_at IS NULL`,
			issueID, sessionPK,
		).Scan(&existingID)
		if err == nil {
			return ErrSpanAlreadyOpen
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		host := strings.TrimSpace(tr.ClientHost)
		if host == "" {
			host = "unknown"
		}
		if err := tx.QueryRow(ctx,
			`INSERT INTO work_span (
				issue_id, session_pk, actor_id, session_id, user_id, client_host,
				model, parent_span_id, started_at, summary
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			RETURNING id`,
			issueID, sessionPK, tr.Actor, tr.SessionID, userID, host,
			modelPtr, in.ParentSpanID, now, summaryPtr,
		).Scan(&spanID); err != nil {
			if isUniqueViolation(err) {
				return ErrSpanAlreadyOpen
			}
			return err
		}

		pk := projectKey
		return emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventSpanStarted, issueKey, tr.Actor, tr.SessionID, map[string]any{
			"span_id": spanID,
		})
	})
	if err != nil {
		return model.WorkSpan{}, err
	}
	return s.GetWorkSpan(ctx, spanID)
}

// GetWorkSpan returns a single work span with its Git ranges and commits.
func (s *Store) GetWorkSpan(ctx context.Context, spanID int64) (model.WorkSpan, error) {
	sp, err := scanWorkSpan(s.pool.QueryRow(ctx,
		`SELECT `+workSpanCols+`
		 FROM work_span ws
		 JOIN issue i ON i.id = ws.issue_id
		 WHERE ws.id = $1`, spanID))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.WorkSpan{}, ErrNotFound
	}
	if err != nil {
		return model.WorkSpan{}, err
	}
	if err := hydrateWorkSpanGitRanges(ctx, s.pool, []*model.WorkSpan{&sp}); err != nil {
		return model.WorkSpan{}, err
	}
	return sp, nil
}

// UpdateWorkSpan updates summary/model or ends a work span.
// Only the owning session or a user actor is permitted to modify a work span.
func (s *Store) UpdateWorkSpan(ctx context.Context, tr Trace, spanID int64, patch WorkSpanPatch) (model.WorkSpan, error) {
	verr := &model.ValidationError{}
	if patch.Outcome != nil && !model.ValidSpanOutcome(*patch.Outcome) {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field: "outcome", Reason: "invalid_format", Message: "completed, handed_off, abandoned, expired, taken_over 중 하나여야 합니다.",
		})
	}
	var cleanedSummary *string
	if patch.Summary.Set && patch.Summary.Value != nil {
		cleaned, msg, ok := model.CleanSpanSummary(*patch.Summary.Value)
		if !ok {
			verr.Fields = append(verr.Fields, model.FieldError{Field: "summary", Reason: "invalid_format", Message: msg})
		} else {
			cleanedSummary = &cleaned
		}
	}
	var cleanedModel *string
	if patch.Model.Set && patch.Model.Value != nil {
		cleaned, msg, ok := model.CleanSpanModel(*patch.Model.Value)
		if !ok {
			verr.Fields = append(verr.Fields, model.FieldError{Field: "model", Reason: "invalid_format", Message: msg})
		} else {
			cleanedModel = &cleaned
		}
	}
	if len(verr.Fields) > 0 {
		return model.WorkSpan{}, verr
	}

	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		var (
			projectID     int64
			projectKey    string
			projectStatus string
			issueKey      string
			spanActor     string
			spanSession   string
			curModel      *string
			curEndedAt    *time.Time
		)
		err := tx.QueryRow(ctx,
			`SELECT i.project_id, p.key, p.status, i.key, ws.actor_id, ws.session_id, ws.model, ws.ended_at
			 FROM work_span ws
			 JOIN issue i ON i.id = ws.issue_id
			 JOIN project p ON p.id = i.project_id
			 WHERE ws.id = $1
			 FOR UPDATE OF ws`, spanID,
		).Scan(&projectID, &projectKey, &projectStatus, &issueKey, &spanActor, &spanSession, &curModel, &curEndedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if model.ProjectStatus(projectStatus) != model.ProjectActive {
			return ErrProjectNotActive
		}

		var actorKind string
		if err := tx.QueryRow(ctx, `SELECT kind FROM actor WHERE id = $1`, tr.Actor).Scan(&actorKind); err != nil {
			return err
		}
		if (spanActor != tr.Actor || spanSession != tr.SessionID) && model.ActorKind(actorKind) != model.ActorUser {
			return ErrSpanForbidden
		}
		if patch.Outcome != nil && curEndedAt != nil {
			return ErrSpanAlreadyEnded
		}

		now := s.now()
		if _, _, err := EnsureSessionAt(ctx, tx, tr, now); err != nil {
			return err
		}

		var sets []string
		var args []any
		setCol := func(col string, v any) {
			args = append(args, v)
			sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
		}
		if patch.Outcome != nil {
			setCol("ended_at", now)
			setCol("outcome", *patch.Outcome)
		}
		if patch.Summary.Set {
			setCol("summary", cleanedSummary)
		}
		if patch.Model.Set {
			setCol("model", cleanedModel)
		} else if curModel == nil && strings.TrimSpace(tr.Model) != "" {
			if cleaned, _, ok := model.CleanSpanModel(tr.Model); ok {
				setCol("model", cleaned)
			}
		}

		if len(sets) > 0 {
			args = append(args, spanID)
			q := fmt.Sprintf("UPDATE work_span SET %s WHERE id = $%d", strings.Join(sets, ", "), len(args))
			if _, err := tx.Exec(ctx, q, args...); err != nil {
				return err
			}
		}
		if patch.Outcome != nil {
			pk := projectKey
			if err := emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventSpanEnded, issueKey, tr.Actor, tr.SessionID, map[string]any{
				"span_id": spanID,
				"outcome": *patch.Outcome,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return model.WorkSpan{}, err
	}
	return s.GetWorkSpan(ctx, spanID)
}

// RecordSpanGit upserts a work or merged Git range and its commits on spanID.
// Allowed on both open and ended spans. Existing range base_sha is preserved immutably.
func (s *Store) RecordSpanGit(ctx context.Context, tr Trace, spanID int64, in RecordSpanGitInput) (model.WorkSpanGitRange, error) {
	verr := &model.ValidationError{}

	kind := in.Kind
	if kind == "" {
		kind = model.SpanGitKindWork
	}
	if !model.ValidSpanGitKind(kind) {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field: "kind", Reason: "invalid_format", Message: "work 또는 merged여야 합니다.",
		})
	}
	repoID, repoMsg, repoOK := model.CleanSpanRepoID(in.RepoID)
	if !repoOK {
		verr.Fields = append(verr.Fields, model.FieldError{Field: "repo_id", Reason: "invalid_format", Message: repoMsg})
	}
	branch, brMsg, brOK := model.CleanSpanBranch(in.Branch)
	if !brOK {
		verr.Fields = append(verr.Fields, model.FieldError{Field: "branch", Reason: "invalid_format", Message: brMsg})
	}
	if !model.ValidGitSHA(in.BaseSHA) {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field: "base_sha", Reason: "invalid_format", Message: "40자 소문자 16진수 SHA여야 합니다.",
		})
	}
	var headSHA *string
	if in.HeadSHA != nil && *in.HeadSHA != "" {
		if !model.ValidGitSHA(*in.HeadSHA) {
			verr.Fields = append(verr.Fields, model.FieldError{
				Field: "head_sha", Reason: "invalid_format", Message: "40자 소문자 16진수 SHA여야 합니다.",
			})
		} else {
			v := *in.HeadSHA
			headSHA = &v
		}
	}
	var integrationSHA *string
	if in.IntegrationSHA != nil && *in.IntegrationSHA != "" {
		if !model.ValidGitSHA(*in.IntegrationSHA) {
			verr.Fields = append(verr.Fields, model.FieldError{
				Field: "integration_sha", Reason: "invalid_format", Message: "40자 소문자 16진수 SHA여야 합니다.",
			})
		} else {
			v := *in.IntegrationSHA
			integrationSHA = &v
		}
	}
	if in.CommitCount != nil && *in.CommitCount < 0 {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field: "commit_count", Reason: "invalid_format", Message: "0 이상의 정수여야 합니다.",
		})
	}

	type cleanCommit struct {
		sha          string
		subject      string
		filesChanged int
		committedAt  *time.Time
	}
	deduped := make([]cleanCommit, 0, len(in.Commits))
	seenSHA := make(map[string]bool, len(in.Commits))
	for i, c := range in.Commits {
		if !model.ValidGitSHA(c.SHA) {
			verr.Fields = append(verr.Fields, model.FieldError{
				Field: fmt.Sprintf("commits[%d].sha", i), Reason: "invalid_format", Message: "40자 소문자 16진수 SHA여야 합니다.",
			})
		}
		subj, subjMsg, subjOK := model.CleanCommitSubject(c.Subject)
		if !subjOK {
			verr.Fields = append(verr.Fields, model.FieldError{
				Field: fmt.Sprintf("commits[%d].subject", i), Reason: "invalid_format", Message: subjMsg,
			})
		}
		if c.FilesChanged < 0 {
			verr.Fields = append(verr.Fields, model.FieldError{
				Field: fmt.Sprintf("commits[%d].files_changed", i), Reason: "invalid_format", Message: "0 이상의 정수여야 합니다.",
			})
		}
		if !seenSHA[c.SHA] {
			seenSHA[c.SHA] = true
			var cat *time.Time
			if c.CommittedAt != nil {
				t := c.CommittedAt.Time()
				cat = &t
			}
			deduped = append(deduped, cleanCommit{
				sha:          c.SHA,
				subject:      subj,
				filesChanged: c.FilesChanged,
				committedAt:  cat,
			})
		}
	}
	if len(verr.Fields) > 0 {
		return model.WorkSpanGitRange{}, verr
	}

	actualCount := len(deduped)
	if in.CommitCount != nil && *in.CommitCount > actualCount {
		actualCount = *in.CommitCount
	}
	storedCommits := deduped
	if len(storedCommits) > model.MaxSpanRangeCommits {
		storedCommits = storedCommits[:model.MaxSpanRangeCommits]
	}

	var out model.WorkSpanGitRange
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		var (
			projectID     int64
			projectKey    string
			projectStatus string
			issueKey      string
			spanActor     string
			spanSession   string
		)
		err := tx.QueryRow(ctx,
			`SELECT i.project_id, p.key, p.status, i.key, ws.actor_id, ws.session_id
			 FROM work_span ws
			 JOIN issue i ON i.id = ws.issue_id
			 JOIN project p ON p.id = i.project_id
			 WHERE ws.id = $1
			 FOR UPDATE OF ws`, spanID,
		).Scan(&projectID, &projectKey, &projectStatus, &issueKey, &spanActor, &spanSession)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if model.ProjectStatus(projectStatus) != model.ProjectActive {
			return ErrProjectNotActive
		}

		var actorKind string
		if err := tx.QueryRow(ctx, `SELECT kind FROM actor WHERE id = $1`, tr.Actor).Scan(&actorKind); err != nil {
			return err
		}
		if (spanActor != tr.Actor || spanSession != tr.SessionID) && model.ActorKind(actorKind) != model.ActorUser {
			return ErrSpanForbidden
		}

		now := s.now()
		if _, _, err := EnsureSessionAt(ctx, tx, tr, now); err != nil {
			return err
		}

		var (
			rangeID          int64
			existingBaseSHA  string
			existingHeadSHA  *string
			existingIntSHA   *string
			existingCount    int
			rangeExists      bool
			finalCommitCount int
			finalBaseSHA     string
			finalHeadSHA     *string
			finalIntSHA      *string
		)
		err = tx.QueryRow(ctx,
			`SELECT id, base_sha, head_sha, integration_sha, commit_count
			 FROM work_span_git_range
			 WHERE span_id = $1 AND kind = $2 AND repo_id = $3 AND branch = $4
			 ORDER BY id ASC LIMIT 1
			 FOR UPDATE`,
			spanID, kind, repoID, branch,
		).Scan(&rangeID, &existingBaseSHA, &existingHeadSHA, &existingIntSHA, &existingCount)
		if err == nil {
			rangeExists = true
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		if !rangeExists {
			finalBaseSHA = in.BaseSHA
			finalHeadSHA = headSHA
			finalIntSHA = integrationSHA
			finalCommitCount = actualCount
			if err := tx.QueryRow(ctx,
				`INSERT INTO work_span_git_range (
					span_id, kind, repo_id, branch, base_sha, head_sha, integration_sha, commit_count, recorded_at
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
				RETURNING id`,
				spanID, kind, repoID, branch, finalBaseSHA, finalHeadSHA, finalIntSHA, finalCommitCount, now,
			).Scan(&rangeID); err != nil {
				return err
			}
			for seq, c := range storedCommits {
				if _, err := tx.Exec(ctx,
					`INSERT INTO work_span_git_commit (range_id, seq, sha, subject, files_changed, committed_at)
					 VALUES ($1, $2, $3, $4, $5, $6)`,
					rangeID, seq, c.sha, c.subject, c.filesChanged, c.committedAt,
				); err != nil {
					return err
				}
			}
		} else {
			// Preserve existing base_sha immutably.
			finalBaseSHA = existingBaseSHA
			finalHeadSHA = existingHeadSHA
			if headSHA != nil {
				finalHeadSHA = headSHA
			}
			finalIntSHA = existingIntSHA
			if integrationSHA != nil {
				finalIntSHA = integrationSHA
			}
			finalCommitCount = existingCount
			if len(deduped) > 0 || in.CommitCount != nil {
				finalCommitCount = actualCount
			}
			if _, err := tx.Exec(ctx,
				`UPDATE work_span_git_range
				 SET head_sha = $1, integration_sha = $2, commit_count = $3, recorded_at = $4
				 WHERE id = $5`,
				finalHeadSHA, finalIntSHA, finalCommitCount, now, rangeID,
			); err != nil {
				return err
			}
			if len(deduped) > 0 {
				if _, err := tx.Exec(ctx, `DELETE FROM work_span_git_commit WHERE range_id = $1`, rangeID); err != nil {
					return err
				}
				for seq, c := range storedCommits {
					if _, err := tx.Exec(ctx,
						`INSERT INTO work_span_git_commit (range_id, seq, sha, subject, files_changed, committed_at)
						 VALUES ($1, $2, $3, $4, $5, $6)`,
						rangeID, seq, c.sha, c.subject, c.filesChanged, c.committedAt,
					); err != nil {
						return err
					}
				}
			}
		}

		pk := projectKey
		if err := emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventSpanGitRecorded, issueKey, tr.Actor, tr.SessionID, map[string]any{
			"span_id":      spanID,
			"range_id":     rangeID,
			"kind":         kind,
			"repo_id":      repoID,
			"commit_count": finalCommitCount,
		}); err != nil {
			return err
		}

		out = model.WorkSpanGitRange{
			ID:             rangeID,
			SpanID:         spanID,
			Kind:           kind,
			RepoID:         repoID,
			Branch:         branch,
			BaseSHA:        finalBaseSHA,
			HeadSHA:        finalHeadSHA,
			IntegrationSHA: finalIntSHA,
			CommitCount:    finalCommitCount,
			RecordedAt:     model.NewTime(now),
		}
		cRows, err := tx.Query(ctx,
			`SELECT id, range_id, seq, sha, subject, files_changed, committed_at
			 FROM work_span_git_commit
			 WHERE range_id = $1
			 ORDER BY seq ASC`, rangeID)
		if err != nil {
			return err
		}
		for cRows.Next() {
			var c model.WorkSpanGitCommit
			var cat *time.Time
			if err := cRows.Scan(&c.ID, &c.RangeID, &c.Seq, &c.SHA, &c.Subject, &c.FilesChanged, &cat); err != nil {
				cRows.Close()
				return err
			}
			c.CommittedAt = toModelTimePtr(cat)
			out.Commits = append(out.Commits, c)
		}
		cRows.Close()
		return cRows.Err()
	})
	return out, err
}

// ListIssueSpans returns work spans for issueKey ordered by started_at DESC, id DESC.
func (s *Store) ListIssueSpans(ctx context.Context, issueKey string, filter WorkSpanFilter) ([]model.WorkSpan, int, error) {
	var issueID int64
	err := s.pool.QueryRow(ctx, `SELECT id FROM issue WHERE key = $1`, issueKey).Scan(&issueID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}

	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM work_span WHERE issue_id = $1`, issueID).Scan(&total); err != nil {
		return nil, 0, err
	}

	args := []any{issueID}
	q := `SELECT ` + workSpanCols + `
		FROM work_span ws
		JOIN issue i ON i.id = ws.issue_id
		WHERE ws.issue_id = $1
		ORDER BY ws.started_at DESC, ws.id DESC`
	if filter.Limit > 0 {
		args = append(args, filter.Limit)
		q += fmt.Sprintf(" LIMIT $%d", len(args))
	}
	if filter.Offset > 0 {
		args = append(args, filter.Offset)
		q += fmt.Sprintf(" OFFSET $%d", len(args))
	}

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	items := []model.WorkSpan{}
	for rows.Next() {
		sp, err := scanWorkSpan(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		items = append(items, sp)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	ptrs := make([]*model.WorkSpan, len(items))
	for i := range items {
		ptrs[i] = &items[i]
	}
	if err := hydrateWorkSpanGitRanges(ctx, s.pool, ptrs); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// ListEpicSpans returns a rollup of work spans across all issues belonging to epicKey.
func (s *Store) ListEpicSpans(ctx context.Context, epicKey string, filter WorkSpanFilter) ([]EpicWorkSpan, int, error) {
	var epicID int64
	err := s.pool.QueryRow(ctx, `SELECT id FROM epic WHERE key = $1`, epicKey).Scan(&epicID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}

	var total int
	if err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM work_span ws JOIN issue i ON i.id = ws.issue_id WHERE i.epic_id = $1`, epicID,
	).Scan(&total); err != nil {
		return nil, 0, err
	}

	args := []any{epicID}
	q := `SELECT ` + workSpanCols + `, i.title
		FROM work_span ws
		JOIN issue i ON i.id = ws.issue_id
		WHERE i.epic_id = $1
		ORDER BY ws.started_at DESC, ws.id DESC`
	if filter.Limit > 0 {
		args = append(args, filter.Limit)
		q += fmt.Sprintf(" LIMIT $%d", len(args))
	}
	if filter.Offset > 0 {
		args = append(args, filter.Offset)
		q += fmt.Sprintf(" OFFSET $%d", len(args))
	}

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	items := []EpicWorkSpan{}
	for rows.Next() {
		var title string
		sp, err := scanWorkSpan(rows, &title)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		items = append(items, EpicWorkSpan{
			WorkSpan:   sp,
			IssueKey:   sp.Issue,
			IssueTitle: title,
		})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	ptrs := make([]*model.WorkSpan, len(items))
	for i := range items {
		ptrs[i] = &items[i].WorkSpan
	}
	if err := hydrateWorkSpanGitRanges(ctx, s.pool, ptrs); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// ListSessionSpans returns work spans created by (actor, sessionID).
func (s *Store) ListSessionSpans(ctx context.Context, actor, sessionID string, filter WorkSpanFilter) ([]model.WorkSpan, int, error) {
	var sessionPK int64
	err := s.pool.QueryRow(ctx,
		`SELECT id FROM session WHERE actor_id = $1 AND session_id = $2`,
		actor, sessionID,
	).Scan(&sessionPK)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}

	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM work_span WHERE session_pk = $1`, sessionPK).Scan(&total); err != nil {
		return nil, 0, err
	}

	args := []any{sessionPK}
	q := `SELECT ` + workSpanCols + `
		FROM work_span ws
		JOIN issue i ON i.id = ws.issue_id
		WHERE ws.session_pk = $1
		ORDER BY ws.started_at DESC, ws.id DESC`
	if filter.Limit > 0 {
		args = append(args, filter.Limit)
		q += fmt.Sprintf(" LIMIT $%d", len(args))
	}
	if filter.Offset > 0 {
		args = append(args, filter.Offset)
		q += fmt.Sprintf(" OFFSET $%d", len(args))
	}

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	items := []model.WorkSpan{}
	for rows.Next() {
		sp, err := scanWorkSpan(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		items = append(items, sp)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	ptrs := make([]*model.WorkSpan, len(items))
	for i := range items {
		ptrs[i] = &items[i]
	}
	if err := hydrateWorkSpanGitRanges(ctx, s.pool, ptrs); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// LookupCommit reverse-looks up a 7..40 char lowercase hex SHA prefix across
// recorded commits and integration_sha values, optionally filtered by repoID.
// Returns ErrNotFound when no matches exist.
func (s *Store) LookupCommit(ctx context.Context, shaPrefix string, repoID string) ([]model.CommitAttribution, error) {
	verr := &model.ValidationError{}
	if !model.ValidGitSHAPrefix(shaPrefix) {
		verr.Fields = append(verr.Fields, model.FieldError{
			Field: "sha", Reason: "invalid_format", Message: "7~40자 소문자 16진수 SHA 접두사여야 합니다.",
		})
	}
	cleanRepo := ""
	if strings.TrimSpace(repoID) != "" {
		norm, msg, ok := model.CleanSpanRepoID(repoID)
		if !ok {
			verr.Fields = append(verr.Fields, model.FieldError{
				Field: "repo", Reason: "invalid_format", Message: msg,
			})
		} else {
			cleanRepo = norm
		}
	}
	if len(verr.Fields) > 0 {
		return nil, verr
	}

	type rangeSHA struct {
		rangeID int64
		sha     string
	}
	seen := make(map[rangeSHA]bool)
	var items []model.CommitAttribution

	// 1. Match work_span_git_commit.sha via text_pattern_ops prefix index.
	cRows, err := s.pool.Query(ctx,
		`SELECT c.sha, c.subject, c.files_changed, c.committed_at,
		        r.repo_id, r.branch, r.kind, r.id,
		        ws.id, i.key, e.key, ws.actor_id, ws.session_id, ws.user_id, ws.client_host, ws.model,
		        ws.started_at, ws.ended_at, ws.outcome
		 FROM work_span_git_commit c
		 JOIN work_span_git_range r ON r.id = c.range_id
		 JOIN work_span ws ON ws.id = r.span_id
		 JOIN issue i ON i.id = ws.issue_id
		 LEFT JOIN epic e ON e.id = i.epic_id
		 WHERE c.sha LIKE $1 || '%'
		   AND ($2 = '' OR r.repo_id = $2)
		 ORDER BY ws.started_at DESC, ws.id DESC, r.id DESC, c.seq ASC`,
		shaPrefix, cleanRepo,
	)
	if err != nil {
		return nil, err
	}
	for cRows.Next() {
		var (
			a           model.CommitAttribution
			committedAt *time.Time
			startedAt   time.Time
			endedAt     *time.Time
		)
		if err := cRows.Scan(
			&a.SHA, &a.Subject, &a.FilesChanged, &committedAt,
			&a.RepoID, &a.Branch, &a.Kind, &a.RangeID,
			&a.SpanID, &a.Issue, &a.EpicKey, &a.Actor, &a.SessionID, &a.UserID, &a.ClientHost, &a.Model,
			&startedAt, &endedAt, &a.SpanOutcome,
		); err != nil {
			cRows.Close()
			return nil, err
		}
		a.MatchedBy = "commit"
		a.CommittedAt = toModelTimePtr(committedAt)
		a.SpanStartedAt = model.NewTime(startedAt)
		a.SpanEndedAt = toModelTimePtr(endedAt)
		seen[rangeSHA{rangeID: a.RangeID, sha: a.SHA}] = true
		items = append(items, a)
	}
	cRows.Close()
	if err := cRows.Err(); err != nil {
		return nil, err
	}

	// 2. Match work_span_git_range.integration_sha via text_pattern_ops prefix index.
	rRows, err := s.pool.Query(ctx,
		`SELECT r.integration_sha,
		        r.repo_id, r.branch, r.kind, r.id,
		        ws.id, i.key, e.key, ws.actor_id, ws.session_id, ws.user_id, ws.client_host, ws.model,
		        ws.started_at, ws.ended_at, ws.outcome
		 FROM work_span_git_range r
		 JOIN work_span ws ON ws.id = r.span_id
		 JOIN issue i ON i.id = ws.issue_id
		 LEFT JOIN epic e ON e.id = i.epic_id
		 WHERE r.integration_sha IS NOT NULL
		   AND r.integration_sha LIKE $1 || '%'
		   AND ($2 = '' OR r.repo_id = $2)
		 ORDER BY ws.started_at DESC, ws.id DESC, r.id DESC`,
		shaPrefix, cleanRepo,
	)
	if err != nil {
		return nil, err
	}
	for rRows.Next() {
		var (
			a         model.CommitAttribution
			startedAt time.Time
			endedAt   *time.Time
		)
		if err := rRows.Scan(
			&a.SHA,
			&a.RepoID, &a.Branch, &a.Kind, &a.RangeID,
			&a.SpanID, &a.Issue, &a.EpicKey, &a.Actor, &a.SessionID, &a.UserID, &a.ClientHost, &a.Model,
			&startedAt, &endedAt, &a.SpanOutcome,
		); err != nil {
			rRows.Close()
			return nil, err
		}
		if seen[rangeSHA{rangeID: a.RangeID, sha: a.SHA}] {
			continue
		}
		a.MatchedBy = "integration_sha"
		a.SpanStartedAt = model.NewTime(startedAt)
		a.SpanEndedAt = toModelTimePtr(endedAt)
		items = append(items, a)
	}
	rRows.Close()
	if err := rRows.Err(); err != nil {
		return nil, err
	}

	if len(items) == 0 {
		return nil, ErrNotFound
	}
	sort.SliceStable(items, func(i, j int) bool {
		ti, tj := items[i].SpanStartedAt.Time(), items[j].SpanStartedAt.Time()
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		if items[i].SpanID != items[j].SpanID {
			return items[i].SpanID > items[j].SpanID
		}
		return items[i].RangeID > items[j].RangeID
	})
	return items, nil
}
