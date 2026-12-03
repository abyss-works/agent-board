package pg

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wsk0715/agent-board/internal/model"
)

// EnsureSession atomically ensures the session row for tr exists inside tx and
// returns its surrogate primary key (session.id) and resolved user_id.
func EnsureSession(ctx context.Context, tx pgx.Tx, tr model.Trace) (int64, *string, error) {
	return EnsureSessionAt(ctx, tx, tr, time.Now())
}

// EnsureSessionTx ensures the session row for tr inside tx using the store's clock.
func (s *Store) EnsureSessionTx(ctx context.Context, tx pgx.Tx, tr Trace) (int64, *string, error) {
	return EnsureSessionAt(ctx, tx, tr, s.now())
}

// EnsureSessionAt ensures the session row for tr inside tx at timestamp at.
func EnsureSessionAt(ctx context.Context, tx pgx.Tx, tr model.Trace, at time.Time) (int64, *string, error) {
	if tx == nil {
		return 0, nil, errors.New("ensure session: nil transaction")
	}
	actor := strings.TrimSpace(tr.Actor)
	sessionID := strings.TrimSpace(tr.SessionID)
	var ve model.ValidationError
	if actor == "" {
		ve.Fields = append(ve.Fields, model.FieldError{
			Field:   "actor",
			Reason:  "required",
			Message: "행위자 ID가 필요합니다.",
		})
	}
	if sessionID == "" {
		ve.Fields = append(ve.Fields, model.FieldError{
			Field:   "session_id",
			Reason:  "required",
			Message: "세션 ID가 필요합니다.",
		})
	}
	if len(ve.Fields) > 0 {
		return 0, nil, &ve
	}

	host := strings.TrimSpace(tr.ClientHost)
	if host == "" {
		host = "unknown"
	}
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC().Truncate(time.Millisecond)

	var userID *string
	if u := strings.TrimSpace(tr.UserID); u != "" {
		userID = &u
	} else {
		var kind string
		err := tx.QueryRow(ctx, `SELECT kind FROM actor WHERE id = $1`, actor).Scan(&kind)
		if err == nil {
			if kind == string(model.ActorUser) {
				u := actor
				userID = &u
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return 0, nil, err
		}
	}

	var sessionPK int64
	var resolvedUserID *string
	if err := tx.QueryRow(ctx,
		`INSERT INTO session (actor_id, session_id, first_seen_at, last_seen_at, last_host, user_id, updated_at)
		 VALUES ($1, $2, $3, $3, $4, $5, $3)
		 ON CONFLICT (actor_id, session_id) DO UPDATE SET
			last_seen_at = GREATEST(session.last_seen_at, EXCLUDED.last_seen_at),
			last_host    = EXCLUDED.last_host,
			user_id      = COALESCE(EXCLUDED.user_id, session.user_id),
			updated_at   = GREATEST(session.updated_at, EXCLUDED.updated_at)
		 RETURNING id, user_id`,
		actor, sessionID, at, host, userID,
	).Scan(&sessionPK, &resolvedUserID); err != nil {
		return 0, nil, err
	}
	return sessionPK, resolvedUserID, nil
}
