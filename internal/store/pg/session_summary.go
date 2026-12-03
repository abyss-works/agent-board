package pg

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wsk0715/agent-board/internal/model"
)

// Querier abstracts pgxpool.Pool and pgx.Tx for read helpers shared with graph.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// SessionAlive reports whether a session with the given lastSeen, waiting state,
// and stateAt is considered active at now (within 30m SessionStaleAfter, or
// within 24h SessionWaitingHold when waiting).
func SessionAlive(lastSeen time.Time, state *string, stateAt *time.Time, now time.Time) bool {
	if now.Sub(lastSeen) <= model.SessionStaleAfter {
		return true
	}
	return state != nil && stateAt != nil && now.Sub(*stateAt) <= model.SessionWaitingHold
}

// LoadSessionSummaries batch-loads SessionSummary records by session surrogate
// primary keys, computing Stale uniformly via SessionAlive at now.
func LoadSessionSummaries(ctx context.Context, q Querier, ids []int64, now time.Time) (map[int64]*model.SessionSummary, error) {
	out := make(map[int64]*model.SessionSummary)
	if len(ids) == 0 {
		return out, nil
	}
	seen := make(map[int64]bool, len(ids))
	uniq := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	if len(uniq) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx,
		`SELECT id, actor_id, session_id, last_host, user_id, role, last_seen_at, state, state_at
		 FROM session
		 WHERE id = ANY($1)`, uniq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			sum      model.SessionSummary
			lastSeen time.Time
			state    *string
			stateAt  *time.Time
		)
		if err := rows.Scan(
			&sum.ID, &sum.Actor, &sum.SessionID, &sum.Host, &sum.UserID, &sum.Role,
			&lastSeen, &state, &stateAt,
		); err != nil {
			return nil, err
		}
		sum.Stale = !SessionAlive(lastSeen, state, stateAt, now)
		cp := sum
		out[sum.ID] = &cp
	}
	return out, rows.Err()
}

// CloneSessionSummary returns a shallow copy of the summary for id from m, or nil.
func CloneSessionSummary(m map[int64]*model.SessionSummary, id *int64) *model.SessionSummary {
	if id == nil || *id <= 0 {
		return nil
	}
	s := m[*id]
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}

func appendSessionID(dst []int64, id *int64) []int64 {
	if id != nil && *id > 0 {
		return append(dst, *id)
	}
	return dst
}
