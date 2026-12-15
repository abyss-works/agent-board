package pg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wsk0715/agent-board/internal/model"
)

const issueCols = `i.id, i.project_id, p.key, i.number, i.key, i.epic_id, e.key, i.milestone_id, m.name,
	i.title, i.body, i.type, i.status, i.priority,
	i.recheck_condition, i.decision_needed, i.status_reason,
	i.verification_state, i.verification_note, i.verified_at, i.verified_by,
	i.version, i.created_at, i.updated_at, i.closed_at,
	i.status_changed_at, i.status_changed_by, i.created_by, i.updated_by, e.source_issue_key,
	i.created_session_id, i.updated_session_id, i.last_worked_session_id,
	i.completed_session_id, i.status_changed_session_id, i.verified_session_id`

const issueFrom = ` FROM issue i
	JOIN project p ON p.id = i.project_id
	LEFT JOIN epic e ON e.id = i.epic_id
	LEFT JOIN milestone m ON m.id = i.milestone_id`

type issueRow struct {
	detail                 IssueDetail
	projectID              int64
	createdSessionID       *int64
	updatedSessionID       *int64
	lastWorkedSessionID    *int64
	completedSessionID     *int64
	statusChangedSessionID *int64
	verifiedSessionID      *int64
}

func scanIssueRow(row pgx.Row) (issueRow, error) { return scanIssueRowExtra(row) }

// scanIssueRowExtra scans the issue columns followed by extra destinations.
func scanIssueRowExtra(row pgx.Row, extra ...any) (issueRow, error) {
	var r issueRow
	var typ, status, prio, verState string
	var verifiedAt, closedAt *time.Time
	var createdAt, updatedAt, statusChangedAt time.Time
	var epicSource *string
	dest := []any{
		&r.detail.ID, &r.projectID, &r.detail.Project, &r.detail.Number, &r.detail.Key,
		&r.detail.EpicID, &r.detail.EpicKey, &r.detail.Milestone, &r.detail.MilestoneName,
		&r.detail.Title, &r.detail.Body, &typ, &status, &prio,
		&r.detail.RecheckCondition, &r.detail.DecisionNeeded, &r.detail.StatusReason,
		&verState, &r.detail.VerificationNote, &verifiedAt, &r.detail.VerifiedBy,
		&r.detail.Version, &createdAt, &updatedAt, &closedAt,
		&statusChangedAt, &r.detail.StatusChangedBy, &r.detail.CreatedBy, &r.detail.UpdatedBy,
		&epicSource,
		&r.createdSessionID, &r.updatedSessionID, &r.lastWorkedSessionID,
		&r.completedSessionID, &r.statusChangedSessionID, &r.verifiedSessionID,
	}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return issueRow{}, err
	}
	// A promoted epic remembers the issue that used to be the parent of its children.
	if epicSource != nil && *epicSource != r.detail.Key {
		r.detail.Parent = epicSource
	}
	r.detail.Type = model.IssueType(typ)
	r.detail.Status = model.IssueStatus(status)
	r.detail.Priority = model.Priority(prio)
	r.detail.VerificationState = model.VerificationState(verState)
	r.detail.VerifiedAt = toModelTimePtr(verifiedAt)
	r.detail.CreatedAt = model.NewTime(createdAt)
	r.detail.UpdatedAt = model.NewTime(updatedAt)
	r.detail.ClosedAt = toModelTimePtr(closedAt)
	r.detail.StatusChangedAt = model.NewTime(statusChangedAt)
	r.detail.Labels = []string{}
	r.detail.DependsOn = []string{}
	r.detail.Refs = []string{}
	return r, nil
}

type pgQuerier = Querier

func hydrateIssueSessions(ctx context.Context, q pgQuerier, rows []*issueRow, now time.Time) error {
	if len(rows) == 0 {
		return nil
	}
	issueIDs := make([]int64, len(rows))
	sessIDs := make([]int64, 0, len(rows)*7)
	for i, r := range rows {
		issueIDs[i] = r.detail.ID
		sessIDs = appendSessionID(sessIDs, r.createdSessionID)
		sessIDs = appendSessionID(sessIDs, r.updatedSessionID)
		sessIDs = appendSessionID(sessIDs, r.lastWorkedSessionID)
		sessIDs = appendSessionID(sessIDs, r.completedSessionID)
		sessIDs = appendSessionID(sessIDs, r.statusChangedSessionID)
		sessIDs = appendSessionID(sessIDs, r.verifiedSessionID)
	}
	claimedByIssue := make(map[int64]*int64)
	claimRows, err := q.Query(ctx,
		`SELECT ic.issue_id, COALESCE(ic.session_pk, s.id)
		 FROM issue_claim ic
		 LEFT JOIN session s ON ic.session_pk IS NULL AND s.actor_id = ic.actor_id AND s.session_id = ic.session_id
		 WHERE ic.issue_id = ANY($1) AND ic.released_at IS NULL
		 ORDER BY ic.id DESC`, issueIDs)
	if err != nil {
		return err
	}
	for claimRows.Next() {
		var iid int64
		var spk *int64
		if err := claimRows.Scan(&iid, &spk); err != nil {
			claimRows.Close()
			return err
		}
		if _, exists := claimedByIssue[iid]; !exists && spk != nil && *spk > 0 {
			id := *spk
			claimedByIssue[iid] = &id
			sessIDs = append(sessIDs, id)
		}
	}
	claimRows.Close()
	if err := claimRows.Err(); err != nil {
		return err
	}

	summaries, err := LoadSessionSummaries(ctx, q, sessIDs, now)
	if err != nil {
		return err
	}
	for _, r := range rows {
		r.detail.CreatedSession = CloneSessionSummary(summaries, r.createdSessionID)
		r.detail.UpdatedSession = CloneSessionSummary(summaries, r.updatedSessionID)
		r.detail.ClaimedSession = CloneSessionSummary(summaries, claimedByIssue[r.detail.ID])
		r.detail.LastWorkedSession = CloneSessionSummary(summaries, r.lastWorkedSessionID)
		r.detail.CompletedSession = CloneSessionSummary(summaries, r.completedSessionID)
		r.detail.StatusChangedSession = CloneSessionSummary(summaries, r.statusChangedSessionID)
		r.detail.VerifiedSession = CloneSessionSummary(summaries, r.verifiedSessionID)
	}
	return nil
}

func hydrateIssueCollections(ctx context.Context, q pgQuerier, details []*IssueDetail) error {
	if len(details) == 0 {
		return nil
	}
	ids := make([]int64, len(details))
	byID := make(map[int64]*IssueDetail, len(details))
	for i, d := range details {
		ids[i] = d.ID
		byID[d.ID] = d
		d.Labels = []string{}
		d.Refs = []string{}
		d.DependsOn = []string{}
		d.WorkSpanCount = 0
		d.GitCommitCount = 0
	}
	rows, err := q.Query(ctx, `SELECT issue_id, label FROM issue_label WHERE issue_id = ANY($1) ORDER BY label ASC`, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var iid int64
		var label string
		if err := rows.Scan(&iid, &label); err != nil {
			rows.Close()
			return err
		}
		if d := byID[iid]; d != nil {
			d.Labels = append(d.Labels, label)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	refRows, err := q.Query(ctx, `SELECT issue_id, ref FROM issue_ref WHERE issue_id = ANY($1) ORDER BY ref ASC`, ids)
	if err != nil {
		return err
	}
	for refRows.Next() {
		var iid int64
		var ref string
		if err := refRows.Scan(&iid, &ref); err != nil {
			refRows.Close()
			return err
		}
		if d := byID[iid]; d != nil {
			d.Refs = append(d.Refs, ref)
		}
	}
	refRows.Close()
	if err := refRows.Err(); err != nil {
		return err
	}

	// Dependencies live in the graph as confirmed depends_on edges between issues.
	depRows, err := q.Query(ctx, `SELECT ge.source_id, t.key
		FROM graph_edge ge JOIN issue t ON t.id = ge.target_id
		WHERE ge.kind = 'depends_on' AND ge.status = 'confirmed'
		  AND ge.source_type = 'issue' AND ge.target_type = 'issue' AND ge.source_id = ANY($1)
		ORDER BY t.key ASC`, ids)
	if err != nil {
		return err
	}
	for depRows.Next() {
		var iid int64
		var key string
		if err := depRows.Scan(&iid, &key); err != nil {
			depRows.Close()
			return err
		}
		if d := byID[iid]; d != nil {
			d.DependsOn = append(d.DependsOn, key)
		}
	}
	depRows.Close()
	if err := depRows.Err(); err != nil {
		return err
	}

	spanRows, err := q.Query(ctx,
		`SELECT ws.issue_id, COUNT(DISTINCT ws.id)::int, COALESCE(SUM(r.commit_count), 0)::int
		 FROM work_span ws
		 LEFT JOIN work_span_git_range r ON r.span_id = ws.id
		 WHERE ws.issue_id = ANY($1)
		 GROUP BY ws.issue_id`, ids)
	if err != nil {
		return err
	}
	for spanRows.Next() {
		var iid int64
		var spanCount, commitCount int
		if err := spanRows.Scan(&iid, &spanCount, &commitCount); err != nil {
			spanRows.Close()
			return err
		}
		if d := byID[iid]; d != nil {
			d.WorkSpanCount = spanCount
			d.GitCommitCount = commitCount
		}
	}
	spanRows.Close()
	return spanRows.Err()
}

func checkEpicForIssueTx(ctx context.Context, tx pgx.Tx, projectID, epicID int64) error {
	var epicProjectID int64
	var status string
	err := tx.QueryRow(ctx, `SELECT project_id, status FROM epic WHERE id = $1`, epicID).Scan(&epicProjectID, &status)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && epicProjectID != projectID) {
		return violation("epic_id", "invalid_value", "같은 프로젝트의 에픽이어야 합니다.")
	}
	if err != nil {
		return err
	}
	if model.EpicStatus(status) == model.EpicDeleted {
		return violation("epic_id", "invalid_value", "삭제된 에픽은 붙일 수 없습니다.")
	}
	return nil
}

func issueContentHash(title, body string, labels, refs []string) string {
	return sha256Hex(title + "\n" + body + "\n" + strings.Join(labels, ",") + "\n" + strings.Join(refs, ","))
}

// CreateIssue creates an issue inside a transaction, enforces active milestone
// scope locks, records an activity row and event, and enqueues an ingest job.
func (s *Store) CreateIssue(ctx context.Context, tr Trace, projectKey string, in CreateIssueInput) (IssueWriteResult, error) {
	projectKey = model.NormalizeProjectKey(projectKey)
	cand := model.Issue{
		Title:             in.Title,
		Body:              in.Body,
		Type:              in.Type,
		Status:            in.Status,
		Priority:          in.Priority,
		Labels:            in.Labels,
		Refs:              in.Refs,
		RecheckCondition:  in.RecheckCondition,
		DecisionNeeded:    in.DecisionNeeded,
		VerificationState: in.VerificationState,
		VerificationNote:  in.VerificationNote,
	}
	if cand.Type == "" {
		cand.Type = model.DefaultIssueType
	}
	if cand.Status == "" {
		cand.Status = model.DefaultIssueStatus
	}
	if cand.Priority == "" {
		cand.Priority = model.DefaultPriority(cand.Type)
	}
	if cand.VerificationState == "" {
		cand.VerificationState = model.DefaultVerificationState
	}
	model.NormalizeIssue(&cand)
	checks := []error{model.ValidateIssue(&cand)}
	if agent, _ := isAgent(ctx, s.pool, tr.Actor); agent {
		// An agent writes every body to the template of its type; the user writes freely.
		checks = append(checks, model.CheckTemplate(cand.Type, cand.Body))
	}
	if err := model.MergeValidation(checks...); err != nil {
		return IssueWriteResult{}, err
	}

	if model.IsPersonalScopeAlias(projectKey) {
		return IssueWriteResult{}, ErrProjectScopeRequired
	}

	var res IssueWriteResult
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		var projectID int64
		var projectScopeKind string
		var projectStatus string
		var nextNum int64
		err := tx.QueryRow(ctx,
			`SELECT id, scope_kind, status, next_number FROM project WHERE key = $1 FOR UPDATE`, projectKey,
		).Scan(&projectID, &projectScopeKind, &projectStatus, &nextNum)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if model.ScopeKind(projectScopeKind) != model.ScopeProject {
			return ErrProjectScopeRequired
		}
		if model.ProjectStatus(projectStatus) != model.ProjectActive {
			return ErrProjectNotActive
		}
		if in.EpicID != nil {
			if err := checkEpicForIssueTx(ctx, tx, projectID, *in.EpicID); err != nil {
				return err
			}
		}
		refTargetsForCreate, err := resolveIssueRefs(ctx, tx, projectID, cand.Refs, nil)
		if err != nil {
			return err
		}
		var forcedReason string
		if in.MilestoneID != nil {
			forcedReason, err = checkMilestoneForIssueTx(ctx, tx, projectID, *in.MilestoneID, cand.Priority, cand.Type, in.Force, in.Reason)
			if err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE project SET next_number = next_number + 1 WHERE id = $1`, projectID); err != nil {
			return err
		}
		now := s.now()
		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}
		var closedAt *time.Time
		if cand.Status.Closed() {
			closedAt = &now
		}
		var verifiedAt *time.Time
		var verifiedBy *string
		var verifiedSessionID *int64
		if cand.VerificationState == model.VerificationVerified {
			verifiedAt = &now
			actor := tr.Actor
			verifiedBy = &actor
			pk := sessionPK
			verifiedSessionID = &pk
		}
		var lastWorkedSessionID *int64
		if cand.Status == model.StatusDoing {
			pk := sessionPK
			lastWorkedSessionID = &pk
		}
		var completedSessionID *int64
		if cand.Status == model.StatusDone || cand.Status == model.StatusReview {
			pk := sessionPK
			completedSessionID = &pk
		}
		issueKey := model.IssueKey(projectKey, nextNum)
		var issueID int64
		if err := tx.QueryRow(ctx,
			`INSERT INTO issue (
				project_id, number, key, epic_id, milestone_id,
				title, body, type, status, priority,
				recheck_condition, decision_needed, status_reason,
				verification_state, verification_note, verified_at, verified_by,
				version, created_at, updated_at, closed_at,
				status_changed_at, status_changed_by, created_by, updated_by,
				created_session_id, updated_session_id, last_worked_session_id,
				completed_session_id, status_changed_session_id, verified_session_id
			) VALUES (
				$1, $2, $3, $4, $5,
				$6, $7, $8, $9, $10,
				$11, $12, NULL,
				$13, $14, $15, $16,
				1, $17, $17, $18,
				$17, $19, $19, $19,
				$20, $20, $21,
				$22, $20, $23
			) RETURNING id`,
			projectID, nextNum, issueKey, in.EpicID, in.MilestoneID,
			cand.Title, cand.Body, string(cand.Type), string(cand.Status), string(cand.Priority),
			cand.RecheckCondition, cand.DecisionNeeded,
			string(cand.VerificationState), cand.VerificationNote, verifiedAt, verifiedBy,
			now, closedAt, tr.Actor,
			sessionPK, lastWorkedSessionID, completedSessionID, verifiedSessionID,
		).Scan(&issueID); err != nil {
			return err
		}
		for _, lbl := range cand.Labels {
			if _, err := tx.Exec(ctx, `INSERT INTO issue_label (issue_id, label) VALUES ($1, $2)`, issueID, lbl); err != nil {
				return err
			}
		}
		if err := insertIssueRefs(ctx, tx, issueID, cand.Refs, refTargetsForCreate); err != nil {
			return err
		}
		changes := map[string]model.Change{
			"title":              makeChange(nil, cand.Title),
			"type":               makeChange(nil, cand.Type),
			"status":             makeChange(nil, cand.Status),
			"priority":           makeChange(nil, cand.Priority),
			"verification_state": makeChange(nil, cand.VerificationState),
			"body":               makeChange(nil, cand.Body),
			"labels":             makeChange(nil, nonNilStrings(cand.Labels)),
			"refs":               makeChange(nil, nonNilStrings(cand.Refs)),
			"parent":             makeChange(nil, nil),
			"depends_on":         makeChange(nil, []string{}),
			"recheck_condition":  makeChange(nil, cand.RecheckCondition),
			"decision_needed":    makeChange(nil, cand.DecisionNeeded),
		}
		if in.EpicID != nil {
			changes["epic_id"] = makeChange(nil, *in.EpicID)
		}
		if in.MilestoneID != nil {
			changes["milestone_id"] = makeChange(nil, *in.MilestoneID)
		}
		if forcedReason != "" {
			changes["milestone_scope_override"] = makeChange(nil, map[string]any{
				"force":  true,
				"reason": forcedReason,
			})
		}
		changesJSON, err := json.Marshal(changes)
		if err != nil {
			return err
		}
		var actID int64
		if err := tx.QueryRow(ctx,
			`INSERT INTO activity (issue_id, kind, actor_id, session_id, client_host, session_pk, user_id, at, changes)
			 VALUES ($1, 'created', $2, $3, $4, $5, $6, $7, $8::jsonb)
			 RETURNING id`,
			issueID, tr.Actor, tr.SessionID, tr.ClientHost, sessionPK, userID, now, string(changesJSON),
		).Scan(&actID); err != nil {
			return err
		}
		pk := projectKey
		if err := emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventIssueCreated, issueKey, tr.Actor, tr.SessionID, map[string]any{
			"activity_id": actID,
		}); err != nil {
			return err
		}
		if cand.Status == model.StatusDoing {
			if _, err := insertIssueClaimTx(ctx, tx, events, projectID, projectKey, issueID, issueKey, tr, sessionPK, userID, nil, now); err != nil {
				return err
			}
		}
		jobID, err := enqueueIngestJobTx(ctx, tx, model.IngestSourceIssue, issueID, issueContentHash(cand.Title, cand.Body, cand.Labels, cand.Refs))
		if err != nil {
			return err
		}
		row, err := scanIssueRow(tx.QueryRow(ctx, `SELECT `+issueCols+issueFrom+` WHERE i.id = $1`, issueID))
		if err != nil {
			return err
		}
		if err := hydrateIssueCollections(ctx, tx, []*IssueDetail{&row.detail}); err != nil {
			return err
		}
		if err := hydrateIssueSessions(ctx, tx, []*issueRow{&row}, now); err != nil {
			return err
		}
		res = IssueWriteResult{Issue: row.detail, IngestJobID: jobID}
		return nil
	})
	return res, err
}

// GetIssue returns an issue by key.
func (s *Store) GetIssue(ctx context.Context, key string) (IssueDetail, error) {
	row, err := scanIssueRow(s.pool.QueryRow(ctx, `SELECT `+issueCols+issueFrom+` WHERE i.key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return IssueDetail{}, ErrNotFound
	}
	if err != nil {
		return IssueDetail{}, err
	}
	if err := hydrateIssueCollections(ctx, s.pool, []*IssueDetail{&row.detail}); err != nil {
		return IssueDetail{}, err
	}
	if err := hydrateIssueSessions(ctx, s.pool, []*issueRow{&row}, s.now()); err != nil {
		return IssueDetail{}, err
	}
	return row.detail, nil
}

// ListIssues returns issues for a project matching filter and the total count before pagination.
func (s *Store) ListIssues(ctx context.Context, projectKey string, filter IssueFilter) ([]IssueDetail, int, error) {
	projectKey = model.NormalizeProjectKey(projectKey)
	if projectKey != "" {
		if _, err := s.GetProject(ctx, projectKey); err != nil {
			return nil, 0, err
		}
	}
	var conds []string
	var args []any
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if projectKey != "" {
		conds = append(conds, "p.key = "+addArg(projectKey))
	}
	if len(filter.Statuses) > 0 {
		vals := make([]string, len(filter.Statuses))
		for i, st := range filter.Statuses {
			vals[i] = string(st)
		}
		conds = append(conds, "i.status = ANY("+addArg(vals)+")")
	}
	if len(filter.Types) > 0 {
		vals := make([]string, len(filter.Types))
		for i, t := range filter.Types {
			vals[i] = string(t)
		}
		conds = append(conds, "i.type = ANY("+addArg(vals)+")")
	}
	if len(filter.Priorities) > 0 {
		vals := make([]string, len(filter.Priorities))
		for i, p := range filter.Priorities {
			vals[i] = string(p)
		}
		conds = append(conds, "i.priority = ANY("+addArg(vals)+")")
	}
	if filter.EpicID != nil {
		conds = append(conds, "i.epic_id = "+addArg(*filter.EpicID))
	}
	if filter.MilestoneID != nil {
		conds = append(conds, "i.milestone_id = "+addArg(*filter.MilestoneID))
	}
	if len(filter.VerificationStates) > 0 {
		vals := make([]string, len(filter.VerificationStates))
		for i, v := range filter.VerificationStates {
			vals[i] = string(v)
		}
		conds = append(conds, "i.verification_state = ANY("+addArg(vals)+")")
	}
	for _, lbl := range filter.Labels {
		conds = append(conds, "EXISTS (SELECT 1 FROM issue_label il WHERE il.issue_id = i.id AND il.label = "+addArg(lbl)+")")
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = ` WHERE ` + strings.Join(conds, ` AND `)
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*)`+issueFrom+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	q := `SELECT ` + issueCols + issueFrom + whereClause + ` ORDER BY i.priority ASC, i.created_at ASC, i.id ASC`
	if filter.Limit > 0 {
		q += ` LIMIT ` + addArg(filter.Limit)
	}
	if filter.Offset > 0 {
		q += ` OFFSET ` + addArg(filter.Offset)
	}

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var scanned []issueRow
	for rows.Next() {
		r, err := scanIssueRow(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		scanned = append(scanned, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	ptrs := make([]*IssueDetail, len(scanned))
	rowPtrs := make([]*issueRow, len(scanned))
	for i := range scanned {
		ptrs[i] = &scanned[i].detail
		rowPtrs[i] = &scanned[i]
	}
	if err := hydrateIssueCollections(ctx, s.pool, ptrs); err != nil {
		return nil, 0, err
	}
	if err := hydrateIssueSessions(ctx, s.pool, rowPtrs, s.now()); err != nil {
		return nil, 0, err
	}
	items := make([]IssueDetail, len(scanned))
	for i := range scanned {
		items[i] = scanned[i].detail
	}
	return items, total, nil
}

func sameInt64Ptr(a, b *int64) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func sameStringPtr(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// UpdateIssue applies a partial update with optional optimistic locking,
// active milestone scope enforcement, activity logging, and ingest enqueuing.
func (s *Store) UpdateIssue(ctx context.Context, tr Trace, key string, expectedVersion *int64, patch IssuePatch) (IssueWriteResult, error) {
	var res IssueWriteResult
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		curRow, err := scanIssueRow(tx.QueryRow(ctx, `SELECT `+issueCols+issueFrom+` WHERE i.key = $1 FOR UPDATE OF i`, key))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := hydrateIssueCollections(ctx, tx, []*IssueDetail{&curRow.detail}); err != nil {
			return err
		}
		var projectStatus string
		if err := tx.QueryRow(ctx, `SELECT status FROM project WHERE id = $1`, curRow.projectID).Scan(&projectStatus); err != nil {
			return err
		}
		if model.ProjectStatus(projectStatus) != model.ProjectActive {
			return ErrProjectNotActive
		}
		cur := curRow.detail
		if expectedVersion != nil && cur.Version != *expectedVersion {
			return ErrVersionMismatch
		}

		next := cur
		if patch.Title != nil {
			next.Title = *patch.Title
		}
		if patch.Body != nil {
			next.Body = *patch.Body
		}
		if patch.Type != nil {
			next.Type = *patch.Type
		}
		if patch.Status != nil {
			next.Status = *patch.Status
		}
		if patch.Priority != nil {
			next.Priority = *patch.Priority
		}
		if patch.EpicID.Set {
			next.EpicID = patch.EpicID.Value
		}
		if patch.MilestoneID.Set {
			next.Milestone = patch.MilestoneID.Value
		}
		if patch.Labels != nil {
			next.Labels = append([]string(nil), (*patch.Labels)...)
		}
		if patch.Refs != nil {
			next.Refs = append([]string(nil), (*patch.Refs)...)
		}
		if patch.RecheckCondition.Set {
			next.RecheckCondition = patch.RecheckCondition.Value
		}
		if patch.DecisionNeeded.Set {
			next.DecisionNeeded = patch.DecisionNeeded.Value
		}
		if patch.VerificationState != nil {
			next.VerificationState = *patch.VerificationState
		}
		if patch.VerificationNote.Set {
			next.VerificationNote = patch.VerificationNote.Value
		}
		model.NormalizeIssue(&next.Issue)

		reason, reasonErr := model.ResolveStatusReason(cur.Status, next.Status, patch.StatusReason)
		checks := []error{model.ValidateIssue(&next.Issue), reasonErr}
		if next.Body != cur.Body || next.Type != cur.Type {
			agent, err := isAgent(ctx, tx, tr.Actor)
			if err != nil {
				return err
			}
			if agent {
				// The resulting type determines which template the body must use.
				checks = append(checks, model.CheckTemplate(next.Type, next.Body))
			}
		}
		if err := model.MergeValidation(checks...); err != nil {
			return err
		}
		if next.EpicID != nil && !sameInt64Ptr(cur.EpicID, next.EpicID) {
			if err := checkEpicForIssueTx(ctx, tx, curRow.projectID, *next.EpicID); err != nil {
				return err
			}
		}
		var forcedReason string
		if next.Milestone != nil && !sameInt64Ptr(cur.Milestone, next.Milestone) {
			forcedReason, err = checkMilestoneForIssueTx(ctx, tx, curRow.projectID, *next.Milestone, next.Priority, next.Type, patch.Force, patch.Reason)
			if err != nil {
				return err
			}
		}

		changes := map[string]model.Change{}
		if cur.Title != next.Title {
			changes["title"] = makeChange(cur.Title, next.Title)
		}
		if cur.Body != next.Body {
			changes["body"] = makeChange(cur.Body, next.Body)
		}
		if cur.Type != next.Type {
			changes["type"] = makeChange(cur.Type, next.Type)
		}
		if cur.Status != next.Status {
			changes["status"] = makeChange(cur.Status, next.Status)
			if reason != nil {
				changes["status_reason"] = makeChange(cur.StatusReason, *reason)
			}
		}
		if cur.Priority != next.Priority {
			changes["priority"] = makeChange(cur.Priority, next.Priority)
		}
		if !sameInt64Ptr(cur.EpicID, next.EpicID) {
			changes["epic_id"] = makeChange(cur.EpicID, next.EpicID)
		}
		if !sameInt64Ptr(cur.Milestone, next.Milestone) {
			changes["milestone_id"] = makeChange(cur.Milestone, next.Milestone)
		}
		if !sameStringSlice(cur.Labels, next.Labels) {
			changes["labels"] = makeChange(cur.Labels, next.Labels)
		}
		if !sameStringSlice(cur.Refs, next.Refs) {
			changes["refs"] = makeChange(cur.Refs, next.Refs)
		}
		if !sameStringPtr(cur.RecheckCondition, next.RecheckCondition) {
			changes["recheck_condition"] = makeChange(cur.RecheckCondition, next.RecheckCondition)
		}
		if !sameStringPtr(cur.DecisionNeeded, next.DecisionNeeded) {
			changes["decision_needed"] = makeChange(cur.DecisionNeeded, next.DecisionNeeded)
		}
		if cur.VerificationState != next.VerificationState {
			changes["verification_state"] = makeChange(cur.VerificationState, next.VerificationState)
		}
		if !sameStringPtr(cur.VerificationNote, next.VerificationNote) {
			changes["verification_note"] = makeChange(cur.VerificationNote, next.VerificationNote)
		}
		if forcedReason != "" {
			changes["milestone_scope_override"] = makeChange(nil, map[string]any{
				"force":  true,
				"reason": forcedReason,
			})
		}
		statusChanged := cur.Status != next.Status
		wantDoing := patch.Status != nil && *patch.Status == model.StatusDoing
		if len(changes) == 0 && !wantDoing {
			if err := hydrateIssueSessions(ctx, tx, []*issueRow{&curRow}, s.now()); err != nil {
				return err
			}
			res = IssueWriteResult{Issue: curRow.detail}
			return nil
		}

		now := s.now()
		var openClaim *pgOpenClaim
		var openValid bool
		if statusChanged || wantDoing {
			openClaim, err = getOpenClaimTx(ctx, tx, cur.ID)
			if err != nil {
				return err
			}
			if openClaim != nil {
				openValid = openClaim.validAt(now)
			}
		}

		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}

		if statusChanged || wantDoing {
			var actorKindStr string
			if err := tx.QueryRow(ctx, `SELECT kind FROM actor WHERE id = $1`, tr.Actor).Scan(&actorKindStr); err != nil {
				return err
			}
			var claimReason *string
			if statusChanged {
				claimReason = reason
			}
			if err := syncClaimOnStatusChangeTx(
				ctx, tx, events, curRow.projectID, cur.Project, cur.ID, cur.Key,
				tr, model.ActorKind(actorKindStr), sessionPK, userID,
				next.Status, claimReason, openClaim, openValid, now,
			); err != nil {
				return err
			}
		}

		if len(changes) == 0 {
			if _, err := tx.Exec(ctx, `UPDATE issue SET last_worked_session_id = $1 WHERE id = $2`, sessionPK, cur.ID); err != nil {
				return err
			}
			updated, err := scanIssueRow(tx.QueryRow(ctx, `SELECT `+issueCols+issueFrom+` WHERE i.id = $1`, cur.ID))
			if err != nil {
				return err
			}
			if err := hydrateIssueCollections(ctx, tx, []*IssueDetail{&updated.detail}); err != nil {
				return err
			}
			if err := hydrateIssueSessions(ctx, tx, []*issueRow{&updated}, now); err != nil {
				return err
			}
			res = IssueWriteResult{Issue: updated.detail}
			return nil
		}

		statusChangedAt := cur.StatusChangedAt.Time()
		statusChangedBy := cur.StatusChangedBy
		statusChangedSessionID := curRow.statusChangedSessionID
		statusReason := cur.StatusReason
		var closedAt *time.Time
		if cur.ClosedAt != nil {
			t := cur.ClosedAt.Time()
			closedAt = &t
		}
		completedSessionID := curRow.completedSessionID
		if statusChanged {
			statusChangedAt = now
			statusChangedBy = tr.Actor
			pk := sessionPK
			statusChangedSessionID = &pk
			statusReason = reason
			switch {
			case !next.Status.Closed():
				closedAt = nil
			case !cur.Status.Closed() || closedAt == nil:
				closedAt = &now
			}
			if next.Status == model.StatusDone || next.Status == model.StatusReview {
				cpk := sessionPK
				completedSessionID = &cpk
			} else {
				completedSessionID = nil
			}
		}
		lastWorkedSessionID := curRow.lastWorkedSessionID
		if cur.Status == model.StatusDoing || next.Status == model.StatusDoing {
			lpk := sessionPK
			lastWorkedSessionID = &lpk
		}
		var verifiedAt *time.Time
		if cur.VerifiedAt != nil {
			t := cur.VerifiedAt.Time()
			verifiedAt = &t
		}
		verifiedBy := cur.VerifiedBy
		verifiedSessionID := curRow.verifiedSessionID
		if cur.VerificationState != next.VerificationState {
			if next.VerificationState == model.VerificationVerified {
				verifiedAt = &now
				a := tr.Actor
				verifiedBy = &a
				vpk := sessionPK
				verifiedSessionID = &vpk
			} else {
				verifiedAt = nil
				verifiedBy = nil
				verifiedSessionID = nil
			}
		}

		if _, err := tx.Exec(ctx,
			`UPDATE issue SET
				epic_id = $1, milestone_id = $2, title = $3, body = $4,
				type = $5, status = $6, priority = $7,
				recheck_condition = $8, decision_needed = $9, status_reason = $10,
				verification_state = $11, verification_note = $12, verified_at = $13, verified_by = $14,
				version = version + 1, updated_at = $15, closed_at = $16,
				status_changed_at = $17, status_changed_by = $18, updated_by = $19,
				updated_session_id = $20, last_worked_session_id = $21,
				completed_session_id = $22, status_changed_session_id = $23, verified_session_id = $24
			 WHERE id = $25`,
			next.EpicID, next.Milestone, next.Title, next.Body,
			string(next.Type), string(next.Status), string(next.Priority),
			next.RecheckCondition, next.DecisionNeeded, statusReason,
			string(next.VerificationState), next.VerificationNote, verifiedAt, verifiedBy,
			now, closedAt, statusChangedAt, statusChangedBy, tr.Actor,
			sessionPK, lastWorkedSessionID, completedSessionID, statusChangedSessionID, verifiedSessionID,
			cur.ID,
		); err != nil {
			return err
		}
		if _, ok := changes["labels"]; ok {
			if _, err := tx.Exec(ctx, `DELETE FROM issue_label WHERE issue_id = $1`, cur.ID); err != nil {
				return err
			}
			for _, lbl := range next.Labels {
				if _, err := tx.Exec(ctx, `INSERT INTO issue_label (issue_id, label) VALUES ($1, $2)`, cur.ID, lbl); err != nil {
					return err
				}
			}
		}
		if _, ok := changes["refs"]; ok {
			kept, err := storedRefTargets(ctx, tx, cur.ID)
			if err != nil {
				return err
			}
			targets, err := resolveIssueRefs(ctx, tx, curRow.projectID, next.Refs, kept)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM issue_ref WHERE issue_id = $1`, cur.ID); err != nil {
				return err
			}
			if err := insertIssueRefs(ctx, tx, cur.ID, next.Refs, targets); err != nil {
				return err
			}
		}

		changesJSON, err := json.Marshal(changes)
		if err != nil {
			return err
		}
		var actID int64
		if err := tx.QueryRow(ctx,
			`INSERT INTO activity (issue_id, kind, actor_id, session_id, client_host, session_pk, user_id, at, changes)
			 VALUES ($1, 'updated', $2, $3, $4, $5, $6, $7, $8::jsonb)
			 RETURNING id`,
			cur.ID, tr.Actor, tr.SessionID, tr.ClientHost, sessionPK, userID, now, string(changesJSON),
		).Scan(&actID); err != nil {
			return err
		}
		pk := cur.Project
		if err := emitEventTx(ctx, tx, events, now, &curRow.projectID, &pk, model.EventIssueUpdated, cur.Key, tr.Actor, tr.SessionID, map[string]any{
			"activity_id": actID,
		}); err != nil {
			return err
		}
		jobID, err := enqueueIngestJobTx(ctx, tx, model.IngestSourceIssue, cur.ID, issueContentHash(next.Title, next.Body, next.Labels, next.Refs))
		if err != nil {
			return err
		}
		updated, err := scanIssueRow(tx.QueryRow(ctx, `SELECT `+issueCols+issueFrom+` WHERE i.id = $1`, cur.ID))
		if err != nil {
			return err
		}
		if err := hydrateIssueCollections(ctx, tx, []*IssueDetail{&updated.detail}); err != nil {
			return err
		}
		if err := hydrateIssueSessions(ctx, tx, []*issueRow{&updated}, now); err != nil {
			return err
		}
		res = IssueWriteResult{Issue: updated.detail, IngestJobID: jobID}
		return nil
	})
	return res, err
}

// DeleteIssue marks an issue deleted with the required status reason and optional If-Match version.
func (s *Store) DeleteIssue(ctx context.Context, tr Trace, key string, expectedVersion *int64, reason string) (IssueDetail, error) {
	deleted := model.StatusDeleted
	patch := IssuePatch{Status: &deleted}
	if reason != "" {
		patch.StatusReason = &reason
	}
	res, err := s.UpdateIssue(ctx, tr, key, expectedVersion, patch)
	return res.Issue, err
}

// VerifyIssue transitions a pending issue to verified. Issues with
// verification_state "none" are rejected with a validation error.
func (s *Store) VerifyIssue(ctx context.Context, tr Trace, key string, expectedVersion *int64) (IssueDetail, error) {
	return s.setIssueVerificationState(ctx, tr, key, model.VerificationVerified, expectedVersion)
}

// UnverifyIssue transitions a verified issue back to pending. Issues with
// verification_state "none" are rejected with a validation error.
func (s *Store) UnverifyIssue(ctx context.Context, tr Trace, key string, expectedVersion *int64) (IssueDetail, error) {
	return s.setIssueVerificationState(ctx, tr, key, model.VerificationPending, expectedVersion)
}

func (s *Store) setIssueVerificationState(ctx context.Context, tr Trace, key string, target model.VerificationState, expectedVersion *int64) (IssueDetail, error) {
	var out IssueDetail
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		curRow, err := scanIssueRow(tx.QueryRow(ctx, `SELECT `+issueCols+issueFrom+` WHERE i.key = $1 FOR UPDATE OF i`, key))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := hydrateIssueCollections(ctx, tx, []*IssueDetail{&curRow.detail}); err != nil {
			return err
		}
		cur := curRow.detail
		if expectedVersion != nil && cur.Version != *expectedVersion {
			return ErrVersionMismatch
		}
		if cur.VerificationState == model.VerificationNone {
			return violation("verification_state", "invalid_value", "검증이 필요하지 않은 이슈입니다.")
		}
		if cur.VerificationState == target {
			if err := hydrateIssueSessions(ctx, tx, []*issueRow{&curRow}, s.now()); err != nil {
				return err
			}
			out = curRow.detail
			return nil
		}
		var projectStatus string
		if err := tx.QueryRow(ctx, `SELECT status FROM project WHERE id = $1`, curRow.projectID).Scan(&projectStatus); err != nil {
			return err
		}
		if model.ProjectStatus(projectStatus) != model.ProjectActive {
			return ErrProjectNotActive
		}
		now := s.now()
		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}
		var verifiedAt *time.Time
		var verifiedBy *string
		var verifiedSessionID *int64
		if target == model.VerificationVerified {
			verifiedAt = &now
			actor := tr.Actor
			verifiedBy = &actor
			vpk := sessionPK
			verifiedSessionID = &vpk
		}
		lastWorkedSessionID := curRow.lastWorkedSessionID
		if cur.Status == model.StatusDoing {
			lpk := sessionPK
			lastWorkedSessionID = &lpk
		}
		if _, err := tx.Exec(ctx,
			`UPDATE issue
			 SET verification_state = $1, verified_at = $2, verified_by = $3,
			     verified_session_id = $4, version = version + 1,
			     updated_at = $5, updated_by = $6, updated_session_id = $7,
			     last_worked_session_id = $8
			 WHERE id = $9`,
			string(target), verifiedAt, verifiedBy, verifiedSessionID,
			now, tr.Actor, sessionPK, lastWorkedSessionID, cur.ID,
		); err != nil {
			return err
		}
		changes := map[string]model.Change{
			"verification_state": makeChange(cur.VerificationState, target),
		}
		changesJSON, err := json.Marshal(changes)
		if err != nil {
			return err
		}
		var actID int64
		if err := tx.QueryRow(ctx,
			`INSERT INTO activity (issue_id, kind, actor_id, session_id, client_host, session_pk, user_id, at, changes)
			 VALUES ($1, 'updated', $2, $3, $4, $5, $6, $7, $8::jsonb)
			 RETURNING id`,
			cur.ID, tr.Actor, tr.SessionID, tr.ClientHost, sessionPK, userID, now, string(changesJSON),
		).Scan(&actID); err != nil {
			return err
		}
		pk := cur.Project
		if err := emitEventTx(ctx, tx, events, now, &curRow.projectID, &pk, model.EventIssueUpdated, cur.Key, tr.Actor, tr.SessionID, map[string]any{
			"activity_id": actID,
		}); err != nil {
			return err
		}
		if _, err := enqueueIngestJobTx(ctx, tx, model.IngestSourceIssue, cur.ID, issueContentHash(cur.Title, cur.Body, cur.Labels, cur.Refs)); err != nil {
			return err
		}
		updated, err := scanIssueRow(tx.QueryRow(ctx, `SELECT `+issueCols+issueFrom+` WHERE i.id = $1`, cur.ID))
		if err != nil {
			return err
		}
		if err := hydrateIssueCollections(ctx, tx, []*IssueDetail{&updated.detail}); err != nil {
			return err
		}
		if err := hydrateIssueSessions(ctx, tx, []*issueRow{&updated}, now); err != nil {
			return err
		}
		out = updated.detail
		return nil
	})
	return out, err
}

// EncodeActivityBody returns searchable PostgreSQL text and, for a body with
// embedded NULs, its original bytes. PostgreSQL text cannot store NUL.
func EncodeActivityBody(body *string) (text *string, raw []byte) {
	if body == nil || !strings.ContainsRune(*body, '\x00') {
		return body, nil
	}
	projection := strings.ReplaceAll(*body, "\x00", " ")
	return &projection, []byte(*body)
}

func activityBodyFromBytes(raw []byte) *string {
	if raw == nil {
		return nil
	}
	body := string(raw)
	return &body
}

// AddComment appends a comment activity row, emits an event, and enqueues an ingest job.
func (s *Store) AddComment(ctx context.Context, tr Trace, issueKey string, in AddCommentInput) (ActivityWriteResult, error) {
	if err := model.ValidateComment(in.Body, in.Summary); err != nil {
		return ActivityWriteResult{}, err
	}
	var res ActivityWriteResult
	err := s.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
		var issueID, projectID int64
		var issueStatus, projectKey, projectStatus string
		err := tx.QueryRow(ctx,
			`SELECT i.id, i.project_id, i.status, p.key, p.status
			 FROM issue i JOIN project p ON p.id = i.project_id
			 WHERE i.key = $1 FOR UPDATE OF i`, issueKey,
		).Scan(&issueID, &projectID, &issueStatus, &projectKey, &projectStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if model.ProjectStatus(projectStatus) != model.ProjectActive {
			return ErrProjectNotActive
		}
		now := s.now()
		sessionPK, userID, err := EnsureSessionAt(ctx, tx, tr, now)
		if err != nil {
			return err
		}
		var ck *string
		if in.CommentKind != nil {
			s := string(*in.CommentKind)
			ck = &s
		}
		body, rawBody := EncodeActivityBody(&in.Body)
		var actID int64
		if err := tx.QueryRow(ctx,
			`INSERT INTO activity (issue_id, kind, actor_id, session_id, client_host, session_pk, user_id, at, body, body_raw, summary, comment_kind)
			 VALUES ($1, 'commented', $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			 RETURNING id`,
			issueID, tr.Actor, tr.SessionID, tr.ClientHost, sessionPK, userID, now, body, rawBody, in.Summary, ck,
		).Scan(&actID); err != nil {
			return err
		}
		if model.IssueStatus(issueStatus) == model.StatusDoing {
			if _, err := tx.Exec(ctx,
				`UPDATE issue SET updated_at = $1, updated_by = $2, updated_session_id = $3, last_worked_session_id = $3 WHERE id = $4`,
				now, tr.Actor, sessionPK, issueID,
			); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx,
				`UPDATE issue SET updated_at = $1, updated_by = $2, updated_session_id = $3 WHERE id = $4`,
				now, tr.Actor, sessionPK, issueID,
			); err != nil {
				return err
			}
		}
		pk := projectKey
		if err := emitEventTx(ctx, tx, events, now, &projectID, &pk, model.EventIssueCommented, issueKey, tr.Actor, tr.SessionID, map[string]any{
			"activity_id": actID,
		}); err != nil {
			return err
		}
		jobID, err := enqueueIngestJobTx(ctx, tx, model.IngestSourceActivity, actID, sha256Hex(in.Body))
		if err != nil {
			return err
		}
		res = ActivityWriteResult{
			Activity: model.Activity{
				ID:          actID,
				Issue:       issueKey,
				Project:     projectKey,
				Kind:        model.ActivityCommented,
				Actor:       tr.Actor,
				SessionID:   tr.SessionID,
				ClientHost:  tr.ClientHost,
				UserID:      userID,
				At:          model.NewTime(now),
				Summary:     in.Summary,
				CommentKind: in.CommentKind,
				Body:        &in.Body,
			},
			IngestJobID: jobID,
		}
		return nil
	})
	return res, err
}

// ListIssueActivities returns all activities of an issue ordered oldest first.
func (s *Store) ListIssueActivities(ctx context.Context, issueKey string, limit, offset int) ([]model.Activity, int, error) {
	var issueID int64
	var projectKey string
	err := s.pool.QueryRow(ctx,
		`SELECT i.id, p.key FROM issue i JOIN project p ON p.id = i.project_id WHERE i.key = $1`, issueKey,
	).Scan(&issueID, &projectKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM activity WHERE issue_id = $1`, issueID).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx,
		`SELECT id, kind, actor_id, session_id, client_host, user_id, at, changes,
		        COALESCE(body_raw, convert_to(body, 'UTF8')), summary, comment_kind
		 FROM activity
		 WHERE issue_id = $1
		 ORDER BY id ASC
		 LIMIT $2 OFFSET $3`, issueID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []model.Activity{}
	for rows.Next() {
		var a model.Activity
		var kind string
		var at time.Time
		var changesRaw, body []byte
		var commentKind *string
		if err := rows.Scan(
			&a.ID, &kind, &a.Actor, &a.SessionID, &a.ClientHost, &a.UserID, &at,
			&changesRaw, &body, &a.Summary, &commentKind,
		); err != nil {
			return nil, 0, err
		}
		a.Issue = issueKey
		a.Project = projectKey
		a.Kind = model.ActivityKind(kind)
		a.At = model.NewTime(at)
		a.Body = activityBodyFromBytes(body)
		if len(changesRaw) > 0 {
			_ = json.Unmarshal(changesRaw, &a.Changes)
		}
		if commentKind != nil {
			ck := model.CommentKind(*commentKind)
			a.CommentKind = &ck
		}
		items = append(items, a)
	}
	return items, total, rows.Err()
}

func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// isAgent reports whether actor is an agent actor.
func isAgent(ctx context.Context, q pgQuerier, actor string) (bool, error) {
	var kind string
	err := q.QueryRow(ctx, `SELECT kind FROM actor WHERE id = $1`, actor).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return model.ActorKind(kind) == model.ActorAgent, nil
}
