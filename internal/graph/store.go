// Package graph manages directed semantic and dependency edges between domain
// nodes (issues, specs, records, epics) and extracts graph relationships from
// source content without mutating source domain tables.
package graph

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wsk0715/agent-board/internal/model"
	"github.com/wsk0715/agent-board/internal/store/pg"
)

const maxUpsertUniqueRetries = 2

// ErrCycle is returned when adding a depends_on or supersedes edge would create
// a directed cycle (including a self-loop).
var ErrCycle = errors.New("cycle")

// Store persists and queries graph_edge records on PostgreSQL.
type Store struct {
	pool    *pgxpool.Pool
	clockMu sync.RWMutex
	nowFn   func() time.Time
}

// Compile-time check that Store implements pg.GraphStore.
var _ pg.GraphStore = (*Store)(nil)

// NewStore returns a graph store backed by pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// SetClock overrides the clock used for timestamps and claim/session liveness checks.
func (s *Store) SetClock(fn func() time.Time) {
	s.clockMu.Lock()
	defer s.clockMu.Unlock()
	s.nowFn = fn
}

func (s *Store) now() time.Time {
	s.clockMu.RLock()
	fn := s.nowFn
	s.clockMu.RUnlock()
	if fn != nil {
		return fn().UTC().Truncate(time.Millisecond)
	}
	return time.Now().UTC().Truncate(time.Millisecond)
}

// UpsertExplicitEdge idempotently records a confirmed explicit edge
// (origin='explicit', status='confirmed'). Cycles on depends_on and supersedes
// are rejected with ErrCycle.
func (s *Store) UpsertExplicitEdge(ctx context.Context, in pg.UpsertEdgeInput) (model.Edge, error) {
	if err := validateEdgeInput(in); err != nil {
		return model.Edge{}, err
	}
	if isSelfLoop(in) {
		return model.Edge{}, ErrCycle
	}

	var lastErr error
	for attempt := 0; attempt <= maxUpsertUniqueRetries; attempt++ {
		edge, err := s.upsertExplicitEdgeOnce(ctx, in)
		if err == nil {
			return edge, nil
		}
		lastErr = err
		if !isUniqueViolation(err) || ctx.Err() != nil {
			return model.Edge{}, err
		}
	}
	return model.Edge{}, lastErr
}

func (s *Store) upsertExplicitEdgeOnce(ctx context.Context, in pg.UpsertEdgeInput) (model.Edge, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return model.Edge{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if requiresCycleCheck(in.Kind) && in.Target != nil {
		if err := lockEdgeKindTx(ctx, tx, in.Kind); err != nil {
			return model.Edge{}, err
		}
		cyclic, err := wouldCreateCycleTx(ctx, tx, in.Source, *in.Target, in.Kind)
		if err != nil {
			return model.Edge{}, err
		}
		if cyclic {
			return model.Edge{}, ErrCycle
		}
	}

	now := s.now()
	createdBy, createdSessionID, err := ensureEdgeTraceTx(ctx, tx, in.Trace, now)
	if err != nil {
		return model.Edge{}, err
	}

	er, err := upsertExplicitEdgeTx(ctx, tx, in, createdBy, createdSessionID)
	if err != nil {
		return model.Edge{}, err
	}
	edge, err := s.hydrateEdgeRow(ctx, tx, er, now)
	if err != nil {
		return model.Edge{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Edge{}, err
	}
	return edge, nil
}

// UpsertInferredEdge persists an inferred graph edge following the review
// policy:
//   - about and related edges are immediately confirmed (origin='inferred', status='confirmed').
//   - supersedes edges are always stored as candidate (origin='inferred', status='candidate')
//     and never auto-confirmed.
//   - Any existing pair already in confirmed or rejected status is preserved
//     without being overwritten.
func (s *Store) UpsertInferredEdge(ctx context.Context, in pg.UpsertEdgeInput) (model.Edge, error) {
	if err := validateEdgeInput(in); err != nil {
		return model.Edge{}, err
	}
	if isSelfLoop(in) {
		return model.Edge{}, ErrCycle
	}

	var lastErr error
	for attempt := 0; attempt <= maxUpsertUniqueRetries; attempt++ {
		edge, err := s.upsertInferredEdgeOnce(ctx, in)
		if err == nil {
			return edge, nil
		}
		lastErr = err
		if !isUniqueViolation(err) || ctx.Err() != nil {
			return model.Edge{}, err
		}
	}
	return model.Edge{}, lastErr
}

func (s *Store) upsertInferredEdgeOnce(ctx context.Context, in pg.UpsertEdgeInput) (model.Edge, error) {
	targetStatus := model.EdgeStatusConfirmed
	if in.Kind == model.EdgeKindSupersedes {
		targetStatus = model.EdgeStatusCandidate
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return model.Edge{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if requiresCycleCheck(in.Kind) && in.Target != nil {
		if err := lockEdgeKindTx(ctx, tx, in.Kind); err != nil {
			return model.Edge{}, err
		}
		cyclic, err := wouldCreateCycleTx(ctx, tx, in.Source, *in.Target, in.Kind)
		if err != nil {
			return model.Edge{}, err
		}
		if cyclic {
			return model.Edge{}, ErrCycle
		}
	}

	now := s.now()
	createdBy, createdSessionID, err := ensureEdgeTraceTx(ctx, tx, in.Trace, now)
	if err != nil {
		return model.Edge{}, err
	}

	// Check for an existing edge on the same pair, prioritizing confirmed/rejected
	// decisions so prior human or explicit decisions are never overwritten.
	existing, found, err := findExistingEdgeTx(ctx, tx, in)
	if err != nil {
		return model.Edge{}, err
	}
	if found {
		switch existing.edge.Status {
		case model.EdgeStatusConfirmed, model.EdgeStatusRejected:
			edge, err := s.hydrateEdgeRow(ctx, tx, existing, now)
			if err != nil {
				return model.Edge{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return model.Edge{}, err
			}
			return edge, nil
		case model.EdgeStatusCandidate:
			// Refresh confidence/evidence on an existing candidate edge.
			updated, err := updateCandidateMetadataTx(ctx, tx, existing.edge.ID, in.Confidence, in.Evidence)
			if err != nil {
				return model.Edge{}, err
			}
			edge, err := s.hydrateEdgeRow(ctx, tx, updated, now)
			if err != nil {
				return model.Edge{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return model.Edge{}, err
			}
			return edge, nil
		}
	}

	er, err := insertEdgeTx(ctx, tx, in, model.EdgeOriginInferred, targetStatus, createdBy, createdSessionID)
	if err != nil {
		return model.Edge{}, err
	}
	edge, err := s.hydrateEdgeRow(ctx, tx, er, now)
	if err != nil {
		return model.Edge{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Edge{}, err
	}
	return edge, nil
}

// ListCandidatesForSource returns all pending candidate supersedes edges
// originating from (sourceType, sourceID), resolved with target display names.
func (s *Store) ListCandidatesForSource(ctx context.Context, sourceType model.GraphNodeType, sourceID int64) ([]pg.SupersedesCandidate, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT e.id,
		       COALESCE(e.target_type, ''),
		       COALESCE(e.target_id, 0),
		       COALESCE(
		           CASE e.target_type
		               WHEN 'issue'  THEN i.key
		               WHEN 'spec'   THEN sp.slug
		               WHEN 'record' THEN rd.name
		               WHEN 'epic'   THEN ep.key
		               ELSE e.unresolved_target_text
		           END,
		           e.unresolved_target_text,
		           ''
		       ) AS target_name,
		       e.confidence,
		       e.evidence
		FROM graph_edge e
		LEFT JOIN issue i ON e.target_type = 'issue' AND e.target_id = i.id
		LEFT JOIN spec_document sp ON e.target_type = 'spec' AND e.target_id = sp.id
		LEFT JOIN record_document rd ON e.target_type = 'record' AND e.target_id = rd.id
		LEFT JOIN epic ep ON e.target_type = 'epic' AND e.target_id = ep.id
		WHERE e.source_type = $1
		  AND e.source_id = $2
		  AND e.kind = 'supersedes'
		  AND e.status = 'candidate'
		ORDER BY e.confidence DESC NULLS LAST, e.id ASC`,
		string(sourceType), sourceID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]pg.SupersedesCandidate, 0)
	for rows.Next() {
		var c pg.SupersedesCandidate
		if err := rows.Scan(&c.EdgeID, &c.TargetType, &c.TargetID, &c.TargetName, &c.Confidence, &c.Evidence); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListEdgesForSource returns all edges originating from (sourceType, sourceID).
func (s *Store) ListEdgesForSource(ctx context.Context, sourceType model.GraphNodeType, sourceID int64) ([]model.Edge, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT e.id, e.project_id, p.key, e.source_type, e.source_id,
		       e.target_type, e.target_id, e.unresolved_target_text,
		       e.kind, e.origin, e.status, e.confidence, e.evidence,
		       e.created_by, e.created_session_id,
		       e.decided_by, e.decided_at, e.decided_session_id, e.created_at
		FROM graph_edge e
		JOIN project p ON p.id = e.project_id
		WHERE e.source_type = $1 AND e.source_id = $2
		ORDER BY e.id ASC`,
		string(sourceType), sourceID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var raw []edgeRow
	for rows.Next() {
		er, err := scanEdgeRow(rows)
		if err != nil {
			return nil, err
		}
		raw = append(raw, er)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return s.hydrateEdgeRows(ctx, s.pool, raw, s.now())
}

// ListCandidates lists candidate edges matching filter in reverse chronological order.
func (s *Store) ListCandidates(ctx context.Context, filter pg.CandidateFilter) ([]pg.EdgeCandidate, error) {
	items, _, err := s.ListCandidatesPaged(ctx, filter)
	return items, err
}

// ListCandidatesPaged lists candidate edges matching filter together with the
// total matching count before pagination.
func (s *Store) ListCandidatesPaged(ctx context.Context, filter pg.CandidateFilter) ([]pg.EdgeCandidate, int, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	args := []any{}
	conds := []string{"e.status = 'candidate'"}
	if strings.TrimSpace(filter.Project) != "" {
		args = append(args, model.NormalizeProjectKey(filter.Project))
		conds = append(conds, fmt.Sprintf("p.key = $%d", len(args)))
	} else {
		conds = append(conds, "p.scope_kind <> 'personal'")
	}
	if filter.Kind != "" {
		args = append(args, string(filter.Kind))
		conds = append(conds, fmt.Sprintf("e.kind = $%d", len(args)))
	}
	if filter.SourceType != "" {
		args = append(args, string(filter.SourceType))
		conds = append(conds, fmt.Sprintf("e.source_type = $%d", len(args)))
	}
	if filter.SourceID > 0 {
		args = append(args, filter.SourceID)
		conds = append(conds, fmt.Sprintf("e.source_id = $%d", len(args)))
	}

	whereClause := strings.Join(conds, " AND ")
	var total int
	if err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM graph_edge e
		JOIN project p ON p.id = e.project_id
		WHERE `+whereClause, args...,
	).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	limitArg := fmt.Sprintf("$%d", len(args)-1)
	offsetArg := fmt.Sprintf("$%d", len(args))

	query := `
		SELECT e.id, e.project_id, p.key, e.source_type, e.source_id,
		       e.target_type, e.target_id, e.unresolved_target_text,
		       e.kind, e.origin, e.status, e.confidence, e.evidence,
		       e.created_by, e.created_session_id,
		       e.decided_by, e.decided_at, e.decided_session_id, e.created_at,
		       COALESCE(
		           CASE e.source_type
		               WHEN 'issue'  THEN si.key
		               WHEN 'spec'   THEN ssp.slug
		               WHEN 'record' THEN srd.name
		               WHEN 'epic'   THEN sep.key
		           END,
		           ''
		       ) AS source_name,
		       COALESCE(
		           CASE e.target_type
		               WHEN 'issue'  THEN ti.key
		               WHEN 'spec'   THEN tsp.slug
		               WHEN 'record' THEN trd.name
		               WHEN 'epic'   THEN tep.key
		               ELSE e.unresolved_target_text
		           END,
		           e.unresolved_target_text,
		           ''
		       ) AS target_name
		FROM graph_edge e
		JOIN project p ON p.id = e.project_id
		LEFT JOIN issue si ON e.source_type = 'issue' AND e.source_id = si.id
		LEFT JOIN spec_document ssp ON e.source_type = 'spec' AND e.source_id = ssp.id
		LEFT JOIN record_document srd ON e.source_type = 'record' AND e.source_id = srd.id
		LEFT JOIN epic sep ON e.source_type = 'epic' AND e.source_id = sep.id
		LEFT JOIN issue ti ON e.target_type = 'issue' AND e.target_id = ti.id
		LEFT JOIN spec_document tsp ON e.target_type = 'spec' AND e.target_id = tsp.id
		LEFT JOIN record_document trd ON e.target_type = 'record' AND e.target_id = trd.id
		LEFT JOIN epic tep ON e.target_type = 'epic' AND e.target_id = tep.id
		WHERE ` + whereClause + `
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT ` + limitArg + ` OFFSET ` + offsetArg

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	type candidateRow struct {
		ec               pg.EdgeCandidate
		createdSessionID *int64
		decidedSessionID *int64
	}
	raw := make([]candidateRow, 0)
	var sessionIDs []int64
	for rows.Next() {
		var (
			cr         candidateRow
			sourceType string
			targetType *string
			kind, orig string
			status     string
			decidedAt  *time.Time
			createdAt  time.Time
		)
		if err := rows.Scan(
			&cr.ec.ID, &cr.ec.ProjectID, &cr.ec.Project, &sourceType, &cr.ec.SourceID,
			&targetType, &cr.ec.TargetID, &cr.ec.UnresolvedTargetText,
			&kind, &orig, &status, &cr.ec.Confidence, &cr.ec.Evidence,
			&cr.ec.CreatedBy, &cr.createdSessionID,
			&cr.ec.DecidedBy, &decidedAt, &cr.decidedSessionID, &createdAt,
			&cr.ec.SourceKeyOrName, &cr.ec.TargetKeyOrName,
		); err != nil {
			return nil, 0, err
		}
		cr.ec.SourceType = model.GraphNodeType(sourceType)
		if targetType != nil {
			tt := model.GraphNodeType(*targetType)
			cr.ec.TargetType = &tt
		}
		cr.ec.Kind = model.EdgeKind(kind)
		cr.ec.Origin = model.EdgeOrigin(orig)
		cr.ec.Status = model.EdgeStatus(status)
		cr.ec.DecidedAt = toModelTimePtr(decidedAt)
		cr.ec.CreatedAt = model.NewTime(createdAt)
		if cr.createdSessionID != nil && *cr.createdSessionID > 0 {
			sessionIDs = append(sessionIDs, *cr.createdSessionID)
		}
		if cr.decidedSessionID != nil && *cr.decidedSessionID > 0 {
			sessionIDs = append(sessionIDs, *cr.decidedSessionID)
		}
		raw = append(raw, cr)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	summaries, err := pg.LoadSessionSummaries(ctx, s.pool, sessionIDs, s.now())
	if err != nil {
		return nil, 0, err
	}
	out := make([]pg.EdgeCandidate, len(raw))
	for i, cr := range raw {
		cr.ec.CreatedSession = pg.CloneSessionSummary(summaries, cr.createdSessionID)
		cr.ec.DecidedSession = pg.CloneSessionSummary(summaries, cr.decidedSessionID)
		out[i] = cr.ec
	}
	return out, total, nil
}

// RemoveEdge transitions an existing edge to status='removed'. Removing an
// already-removed edge is idempotent and returns the current row.
func (s *Store) RemoveEdge(ctx context.Context, actorID string, edgeID int64) (model.Edge, error) {
	return s.removeEdge(ctx, actorID, nil, edgeID)
}

// RemoveEdgeWithTrace removes an edge while recording session attribution from tr.
func (s *Store) RemoveEdgeWithTrace(ctx context.Context, tr pg.Trace, edgeID int64) (model.Edge, error) {
	return s.removeEdge(ctx, tr.Actor, &tr, edgeID)
}

func (s *Store) removeEdge(ctx context.Context, actorID string, tr *pg.Trace, edgeID int64) (model.Edge, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return model.Edge{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := s.now()
	cur, err := getEdgeForUpdateTx(ctx, tx, edgeID)
	if err != nil {
		return model.Edge{}, err
	}
	if cur.edge.Status == model.EdgeStatusRemoved {
		edge, err := s.hydrateEdgeRow(ctx, tx, cur, now)
		if err != nil {
			return model.Edge{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return model.Edge{}, err
		}
		return edge, nil
	}

	decidedBy, decidedSessionID, err := ensureEdgeTraceTx(ctx, tx, tr, now)
	if err != nil {
		return model.Edge{}, err
	}
	if decidedBy == nil && strings.TrimSpace(actorID) != "" {
		a := strings.TrimSpace(actorID)
		decidedBy = &a
	}
	row := tx.QueryRow(ctx, `
		UPDATE graph_edge e
		SET status = 'removed',
		    decided_by = $2,
		    decided_at = $3,
		    decided_session_id = $4
		FROM project p
		WHERE e.id = $1 AND p.id = e.project_id
		RETURNING e.id, e.project_id, p.key, e.source_type, e.source_id,
		          e.target_type, e.target_id, e.unresolved_target_text,
		          e.kind, e.origin, e.status, e.confidence, e.evidence,
		          e.created_by, e.created_session_id,
		          e.decided_by, e.decided_at, e.decided_session_id, e.created_at`,
		edgeID, decidedBy, now, decidedSessionID,
	)
	updated, err := scanEdgeRow(row)
	if err != nil {
		return model.Edge{}, err
	}
	edge, err := s.hydrateEdgeRow(ctx, tx, updated, now)
	if err != nil {
		return model.Edge{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Edge{}, err
	}
	return edge, nil
}

// ConfirmEdge transitions a candidate edge to confirmed, returning
// pg.EdgeAlreadyDecidedError if the edge is no longer in candidate state.
func (s *Store) ConfirmEdge(ctx context.Context, actorID string, edgeID int64) (model.Edge, error) {
	return s.decideEdge(ctx, actorID, nil, edgeID, model.EdgeStatusConfirmed)
}

// ConfirmEdgeWithTrace confirms a candidate edge while recording session attribution from tr.
func (s *Store) ConfirmEdgeWithTrace(ctx context.Context, tr pg.Trace, edgeID int64) (model.Edge, error) {
	return s.decideEdge(ctx, tr.Actor, &tr, edgeID, model.EdgeStatusConfirmed)
}

// RejectEdge transitions a candidate edge to rejected, returning
// pg.EdgeAlreadyDecidedError if the edge is no longer in candidate state.
func (s *Store) RejectEdge(ctx context.Context, actorID string, edgeID int64) (model.Edge, error) {
	return s.decideEdge(ctx, actorID, nil, edgeID, model.EdgeStatusRejected)
}

// RejectEdgeWithTrace rejects a candidate edge while recording session attribution from tr.
func (s *Store) RejectEdgeWithTrace(ctx context.Context, tr pg.Trace, edgeID int64) (model.Edge, error) {
	return s.decideEdge(ctx, tr.Actor, &tr, edgeID, model.EdgeStatusRejected)
}

func (s *Store) decideEdge(ctx context.Context, actorID string, tr *pg.Trace, edgeID int64, targetStatus model.EdgeStatus) (model.Edge, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return model.Edge{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Read edge kind without locking first so advisory lock acquisition order
	// (lockEdgeKindTx -> FOR UPDATE OF e) matches UpsertExplicitEdge and
	// UpsertInferredEdge and avoids AB-BA deadlocks.
	var kindRaw string
	if err := tx.QueryRow(ctx, `SELECT kind FROM graph_edge WHERE id = $1`, edgeID).Scan(&kindRaw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Edge{}, pg.ErrNotFound
		}
		return model.Edge{}, err
	}
	edgeKind := model.EdgeKind(kindRaw)
	if requiresCycleCheck(edgeKind) {
		if err := lockEdgeKindTx(ctx, tx, edgeKind); err != nil {
			return model.Edge{}, err
		}
	}

	now := s.now()
	cur, err := getEdgeForUpdateTx(ctx, tx, edgeID)
	if err != nil {
		return model.Edge{}, err
	}
	if cur.edge.Status != model.EdgeStatusCandidate {
		return model.Edge{}, &pg.EdgeAlreadyDecidedError{EdgeID: edgeID, Status: cur.edge.Status}
	}
	if targetStatus == model.EdgeStatusConfirmed && requiresCycleCheck(cur.edge.Kind) && cur.edge.TargetType != nil && cur.edge.TargetID != nil {
		cyclic, err := wouldCreateCycleTx(ctx, tx,
			pg.NodeRef{Type: cur.edge.SourceType, ID: cur.edge.SourceID},
			pg.NodeRef{Type: *cur.edge.TargetType, ID: *cur.edge.TargetID},
			cur.edge.Kind,
		)
		if err != nil {
			return model.Edge{}, err
		}
		if cyclic {
			return model.Edge{}, ErrCycle
		}
	}

	decidedBy, decidedSessionID, err := ensureEdgeTraceTx(ctx, tx, tr, now)
	if err != nil {
		return model.Edge{}, err
	}
	if decidedBy == nil && strings.TrimSpace(actorID) != "" {
		a := strings.TrimSpace(actorID)
		decidedBy = &a
	}
	row := tx.QueryRow(ctx, `
		UPDATE graph_edge e
		SET status = $2,
		    decided_by = $3,
		    decided_at = $4,
		    decided_session_id = $5
		FROM project p
		WHERE e.id = $1 AND p.id = e.project_id
		RETURNING e.id, e.project_id, p.key, e.source_type, e.source_id,
		          e.target_type, e.target_id, e.unresolved_target_text,
		          e.kind, e.origin, e.status, e.confidence, e.evidence,
		          e.created_by, e.created_session_id,
		          e.decided_by, e.decided_at, e.decided_session_id, e.created_at`,
		edgeID, string(targetStatus), decidedBy, now, decidedSessionID,
	)
	updated, err := scanEdgeRow(row)
	if err != nil {
		return model.Edge{}, err
	}
	edge, err := s.hydrateEdgeRow(ctx, tx, updated, now)
	if err != nil {
		return model.Edge{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Edge{}, err
	}
	return edge, nil
}

func validateEdgeInput(in pg.UpsertEdgeInput) error {
	if _, ok := model.ParseGraphNodeType(string(in.Source.Type)); !ok || in.Source.ID <= 0 {
		return fmt.Errorf("invalid source node (%q, %d)", in.Source.Type, in.Source.ID)
	}
	if _, ok := model.ParseEdgeKind(string(in.Kind)); !ok {
		return fmt.Errorf("invalid edge kind %q", in.Kind)
	}
	hasTarget := in.Target != nil
	hasUnresolved := in.UnresolvedTargetText != nil && strings.TrimSpace(*in.UnresolvedTargetText) != ""
	if hasTarget == hasUnresolved {
		return errors.New("edge must specify either target or unresolved_target_text, not both")
	}
	if hasTarget {
		if _, ok := model.ParseGraphNodeType(string(in.Target.Type)); !ok || in.Target.ID <= 0 {
			return fmt.Errorf("invalid target node (%q, %d)", in.Target.Type, in.Target.ID)
		}
	}
	if in.Confidence != nil && (*in.Confidence < 0 || *in.Confidence > 1) {
		return fmt.Errorf("confidence %v out of [0, 1] range", *in.Confidence)
	}
	return nil
}

func isSelfLoop(in pg.UpsertEdgeInput) bool {
	return in.Target != nil && in.Source.Type == in.Target.Type && in.Source.ID == in.Target.ID
}

func requiresCycleCheck(kind model.EdgeKind) bool {
	return kind == model.EdgeKindDependsOn || kind == model.EdgeKindSupersedes
}

func lockEdgeKindTx(ctx context.Context, tx pgx.Tx, kind model.EdgeKind) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('graph_edge_cycle:' || $1))`, string(kind))
	return err
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// wouldCreateCycleTx returns true if adding source -> target of the given kind
// would create a directed cycle among confirmed edges of the same kind.
// Uses UNION for global node deduplication so traversal stays O(V+E) on DAGs
// with many shared paths.
func wouldCreateCycleTx(ctx context.Context, tx pgx.Tx, source, target pg.NodeRef, kind model.EdgeKind) (bool, error) {
	if source.Type == target.Type && source.ID == target.ID {
		return true, nil
	}
	var reachable bool
	err := tx.QueryRow(ctx, `
		WITH RECURSIVE reach(node_type, node_id) AS (
			SELECT $1::text, $2::bigint
			UNION
			SELECT e.target_type, e.target_id
			FROM graph_edge e
			JOIN reach r ON e.source_type = r.node_type AND e.source_id = r.node_id
			WHERE e.kind = $3
			  AND e.status = 'confirmed'
			  AND e.target_type IS NOT NULL
			  AND e.target_id IS NOT NULL
		)
		SELECT EXISTS (
			SELECT 1 FROM reach WHERE node_type = $4 AND node_id = $5
		)`,
		string(target.Type), target.ID, string(kind), string(source.Type), source.ID,
	).Scan(&reachable)
	return reachable, err
}

func findExistingEdgeTx(ctx context.Context, tx pgx.Tx, in pg.UpsertEdgeInput) (edgeRow, bool, error) {
	var row pgx.Row
	if in.Target != nil {
		row = tx.QueryRow(ctx, `
			SELECT e.id, e.project_id, p.key, e.source_type, e.source_id,
			       e.target_type, e.target_id, e.unresolved_target_text,
			       e.kind, e.origin, e.status, e.confidence, e.evidence,
			       e.created_by, e.created_session_id,
			       e.decided_by, e.decided_at, e.decided_session_id, e.created_at
			FROM graph_edge e
			JOIN project p ON p.id = e.project_id
			WHERE e.source_type = $1
			  AND e.source_id = $2
			  AND e.target_type = $3
			  AND e.target_id = $4
			  AND e.kind = $5
			  AND e.status IN ('confirmed', 'rejected', 'candidate')
			ORDER BY CASE e.status
			             WHEN 'confirmed' THEN 1
			             WHEN 'rejected'  THEN 2
			             WHEN 'candidate' THEN 3
			             ELSE 4
			         END,
			         e.id DESC
			LIMIT 1
			FOR UPDATE OF e`,
			string(in.Source.Type), in.Source.ID, string(in.Target.Type), in.Target.ID, string(in.Kind),
		)
	} else {
		unresolved := strings.TrimSpace(*in.UnresolvedTargetText)
		row = tx.QueryRow(ctx, `
			SELECT e.id, e.project_id, p.key, e.source_type, e.source_id,
			       e.target_type, e.target_id, e.unresolved_target_text,
			       e.kind, e.origin, e.status, e.confidence, e.evidence,
			       e.created_by, e.created_session_id,
			       e.decided_by, e.decided_at, e.decided_session_id, e.created_at
			FROM graph_edge e
			JOIN project p ON p.id = e.project_id
			WHERE e.source_type = $1
			  AND e.source_id = $2
			  AND e.unresolved_target_text = $3
			  AND e.kind = $4
			  AND e.status IN ('confirmed', 'rejected', 'candidate')
			ORDER BY CASE e.status
			             WHEN 'confirmed' THEN 1
			             WHEN 'rejected'  THEN 2
			             WHEN 'candidate' THEN 3
			             ELSE 4
			         END,
			         e.id DESC
			LIMIT 1
			FOR UPDATE OF e`,
			string(in.Source.Type), in.Source.ID, unresolved, string(in.Kind),
		)
	}
	edge, err := scanEdgeRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return edgeRow{}, false, nil
	}
	if err != nil {
		return edgeRow{}, false, err
	}
	return edge, true, nil
}

func upsertExplicitEdgeTx(ctx context.Context, tx pgx.Tx, in pg.UpsertEdgeInput, createdBy *string, createdSessionID *int64) (edgeRow, error) {
	// Look for an existing live (confirmed/candidate) row first so explicit writes
	// promote any candidate row to explicit+confirmed idempotently.
	existing, found, err := findLiveEdgeTx(ctx, tx, in)
	if err != nil {
		return edgeRow{}, err
	}
	if found {
		row := tx.QueryRow(ctx, `
			UPDATE graph_edge e
			SET origin = 'explicit',
			    status = 'confirmed',
			    confidence = COALESCE($2, e.confidence),
			    evidence = COALESCE($3, e.evidence),
			    created_by = COALESCE(e.created_by, $4),
			    created_session_id = COALESCE(e.created_session_id, $5)
			FROM project p
			WHERE e.id = $1 AND p.id = e.project_id
			RETURNING e.id, e.project_id, p.key, e.source_type, e.source_id,
			          e.target_type, e.target_id, e.unresolved_target_text,
			          e.kind, e.origin, e.status, e.confidence, e.evidence,
			          e.created_by, e.created_session_id,
			          e.decided_by, e.decided_at, e.decided_session_id, e.created_at`,
			existing.edge.ID, in.Confidence, in.Evidence, createdBy, createdSessionID,
		)
		return scanEdgeRow(row)
	}
	return insertEdgeTx(ctx, tx, in, model.EdgeOriginExplicit, model.EdgeStatusConfirmed, createdBy, createdSessionID)
}

func findLiveEdgeTx(ctx context.Context, tx pgx.Tx, in pg.UpsertEdgeInput) (edgeRow, bool, error) {
	var row pgx.Row
	if in.Target != nil {
		row = tx.QueryRow(ctx, `
			SELECT e.id, e.project_id, p.key, e.source_type, e.source_id,
			       e.target_type, e.target_id, e.unresolved_target_text,
			       e.kind, e.origin, e.status, e.confidence, e.evidence,
			       e.created_by, e.created_session_id,
			       e.decided_by, e.decided_at, e.decided_session_id, e.created_at
			FROM graph_edge e
			JOIN project p ON p.id = e.project_id
			WHERE e.source_type = $1
			  AND e.source_id = $2
			  AND e.target_type = $3
			  AND e.target_id = $4
			  AND e.kind = $5
			  AND e.status IN ('confirmed', 'candidate')
			LIMIT 1
			FOR UPDATE OF e`,
			string(in.Source.Type), in.Source.ID, string(in.Target.Type), in.Target.ID, string(in.Kind),
		)
	} else {
		unresolved := strings.TrimSpace(*in.UnresolvedTargetText)
		row = tx.QueryRow(ctx, `
			SELECT e.id, e.project_id, p.key, e.source_type, e.source_id,
			       e.target_type, e.target_id, e.unresolved_target_text,
			       e.kind, e.origin, e.status, e.confidence, e.evidence,
			       e.created_by, e.created_session_id,
			       e.decided_by, e.decided_at, e.decided_session_id, e.created_at
			FROM graph_edge e
			JOIN project p ON p.id = e.project_id
			WHERE e.source_type = $1
			  AND e.source_id = $2
			  AND e.unresolved_target_text = $3
			  AND e.kind = $4
			  AND e.status IN ('confirmed', 'candidate')
			LIMIT 1
			FOR UPDATE OF e`,
			string(in.Source.Type), in.Source.ID, unresolved, string(in.Kind),
		)
	}
	edge, err := scanEdgeRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return edgeRow{}, false, nil
	}
	if err != nil {
		return edgeRow{}, false, err
	}
	return edge, true, nil
}

func updateCandidateMetadataTx(ctx context.Context, tx pgx.Tx, edgeID int64, confidence *float64, evidence *string) (edgeRow, error) {
	row := tx.QueryRow(ctx, `
		UPDATE graph_edge e
		SET confidence = COALESCE($2, e.confidence),
		    evidence = COALESCE($3, e.evidence)
		FROM project p
		WHERE e.id = $1 AND p.id = e.project_id
		RETURNING e.id, e.project_id, p.key, e.source_type, e.source_id,
		          e.target_type, e.target_id, e.unresolved_target_text,
		          e.kind, e.origin, e.status, e.confidence, e.evidence,
		          e.created_by, e.created_session_id,
		          e.decided_by, e.decided_at, e.decided_session_id, e.created_at`,
		edgeID, confidence, evidence,
	)
	return scanEdgeRow(row)
}

func insertEdgeTx(ctx context.Context, tx pgx.Tx, in pg.UpsertEdgeInput, origin model.EdgeOrigin, status model.EdgeStatus, createdBy *string, createdSessionID *int64) (edgeRow, error) {
	var targetType *string
	var targetID *int64
	var unresolved *string
	if in.Target != nil {
		tt := string(in.Target.Type)
		tid := in.Target.ID
		targetType = &tt
		targetID = &tid
	} else if in.UnresolvedTargetText != nil {
		u := strings.TrimSpace(*in.UnresolvedTargetText)
		unresolved = &u
	}

	row := tx.QueryRow(ctx, `
		WITH ins AS (
			INSERT INTO graph_edge (
				project_id, source_type, source_id, target_type, target_id,
				unresolved_target_text, kind, origin, status, confidence, evidence,
				created_by, created_session_id
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			RETURNING id, project_id, source_type, source_id, target_type, target_id,
			          unresolved_target_text, kind, origin, status, confidence, evidence,
			          created_by, created_session_id,
			          decided_by, decided_at, decided_session_id, created_at
		)
		SELECT ins.id, ins.project_id, p.key, ins.source_type, ins.source_id,
		       ins.target_type, ins.target_id, ins.unresolved_target_text,
		       ins.kind, ins.origin, ins.status, ins.confidence, ins.evidence,
		       ins.created_by, ins.created_session_id,
		       ins.decided_by, ins.decided_at, ins.decided_session_id, ins.created_at
		FROM ins
		JOIN project p ON p.id = ins.project_id`,
		in.ProjectID, string(in.Source.Type), in.Source.ID,
		targetType, targetID, unresolved,
		string(in.Kind), string(origin), string(status),
		in.Confidence, in.Evidence, createdBy, createdSessionID,
	)
	return scanEdgeRow(row)
}

func getEdgeForUpdateTx(ctx context.Context, tx pgx.Tx, edgeID int64) (edgeRow, error) {
	row := tx.QueryRow(ctx, `
		SELECT e.id, e.project_id, p.key, e.source_type, e.source_id,
		       e.target_type, e.target_id, e.unresolved_target_text,
		       e.kind, e.origin, e.status, e.confidence, e.evidence,
		       e.created_by, e.created_session_id,
		       e.decided_by, e.decided_at, e.decided_session_id, e.created_at
		FROM graph_edge e
		JOIN project p ON p.id = e.project_id
		WHERE e.id = $1
		FOR UPDATE OF e`,
		edgeID,
	)
	edge, err := scanEdgeRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return edgeRow{}, pg.ErrNotFound
	}
	return edge, err
}

func ensureEdgeTraceTx(ctx context.Context, tx pgx.Tx, tr *pg.Trace, at time.Time) (*string, *int64, error) {
	if tr == nil {
		return nil, nil, nil
	}
	actor := strings.TrimSpace(tr.Actor)
	sessionID := strings.TrimSpace(tr.SessionID)
	if actor != "" && sessionID != "" {
		sid, _, err := pg.EnsureSessionAt(ctx, tx, *tr, at)
		if err != nil {
			return nil, nil, err
		}
		return &actor, &sid, nil
	}
	if actor != "" {
		return &actor, nil, nil
	}
	return nil, nil, nil
}

type edgeRow struct {
	edge             model.Edge
	createdSessionID *int64
	decidedSessionID *int64
}

func (s *Store) hydrateEdgeRow(ctx context.Context, q pg.Querier, er edgeRow, now time.Time) (model.Edge, error) {
	out, err := s.hydrateEdgeRows(ctx, q, []edgeRow{er}, now)
	if err != nil || len(out) == 0 {
		return model.Edge{}, err
	}
	return out[0], nil
}

func (s *Store) hydrateEdgeRows(ctx context.Context, q pg.Querier, rows []edgeRow, now time.Time) ([]model.Edge, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	var ids []int64
	for _, r := range rows {
		if r.createdSessionID != nil && *r.createdSessionID > 0 {
			ids = append(ids, *r.createdSessionID)
		}
		if r.decidedSessionID != nil && *r.decidedSessionID > 0 {
			ids = append(ids, *r.decidedSessionID)
		}
	}
	summaries, err := pg.LoadSessionSummaries(ctx, q, ids, now)
	if err != nil {
		return nil, err
	}
	out := make([]model.Edge, len(rows))
	for i, r := range rows {
		r.edge.CreatedSession = pg.CloneSessionSummary(summaries, r.createdSessionID)
		r.edge.DecidedSession = pg.CloneSessionSummary(summaries, r.decidedSessionID)
		out[i] = r.edge
	}
	return out, nil
}

type edgeScanner interface {
	Scan(dest ...any) error
}

func scanEdgeRow(row edgeScanner) (edgeRow, error) {
	var (
		er         edgeRow
		sourceType string
		targetType *string
		kind       string
		origin     string
		status     string
		decidedAt  *time.Time
		createdAt  time.Time
	)
	if err := row.Scan(
		&er.edge.ID, &er.edge.ProjectID, &er.edge.Project, &sourceType, &er.edge.SourceID,
		&targetType, &er.edge.TargetID, &er.edge.UnresolvedTargetText,
		&kind, &origin, &status, &er.edge.Confidence, &er.edge.Evidence,
		&er.edge.CreatedBy, &er.createdSessionID,
		&er.edge.DecidedBy, &decidedAt, &er.decidedSessionID, &createdAt,
	); err != nil {
		return edgeRow{}, err
	}
	er.edge.SourceType = model.GraphNodeType(sourceType)
	if targetType != nil {
		tt := model.GraphNodeType(*targetType)
		er.edge.TargetType = &tt
	}
	er.edge.Kind = model.EdgeKind(kind)
	er.edge.Origin = model.EdgeOrigin(origin)
	er.edge.Status = model.EdgeStatus(status)
	er.edge.DecidedAt = toModelTimePtr(decidedAt)
	er.edge.CreatedAt = model.NewTime(createdAt)
	return er, nil
}

func toModelTimePtr(t *time.Time) *model.Time {
	if t == nil {
		return nil
	}
	mt := model.NewTime(*t)
	return &mt
}
