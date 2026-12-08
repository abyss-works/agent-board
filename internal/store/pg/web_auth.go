package pg

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wsk0715/agent-board/internal/model"
)

const (
	webSessionCols = `id, actor_id, label, created_at, expires_at, last_used_at, revoked_at`
	passkeyCols    = `id, actor_id, credential_id, alg, public_key_der, sign_count, transports, name, created_at, last_used_at, revoked_at`
	authLinkCols   = `id, actor_id, kind, created_by, created_at, expires_at, used_at, revoked_at`
)

func normalizeWebAuthTime(t time.Time, fallback func() time.Time) time.Time {
	if t.IsZero() {
		return fallback()
	}
	return t.UTC().Truncate(time.Millisecond)
}

func encodeTransports(transports []string) string {
	if len(transports) == 0 {
		return ""
	}
	parts := make([]string, 0, len(transports))
	for _, t := range transports {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, ",")
}

func decodeTransports(raw string) []string {
	if raw == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

func scanWebSession(row pgx.Row) (*model.WebSession, error) {
	var (
		sess      model.WebSession
		createdAt time.Time
		expiresAt time.Time
		lastUsed  *time.Time
		revokedAt *time.Time
	)
	if err := row.Scan(
		&sess.ID, &sess.Actor, &sess.Label, &createdAt, &expiresAt, &lastUsed, &revokedAt,
	); err != nil {
		return nil, err
	}
	sess.CreatedAt = model.NewTime(createdAt)
	sess.ExpiresAt = model.NewTime(expiresAt)
	sess.LastUsedAt = toModelTimePtr(lastUsed)
	sess.RevokedAt = toModelTimePtr(revokedAt)
	return &sess, nil
}

func scanPasskey(row pgx.Row) (*model.PasskeyCredential, error) {
	var (
		cred          model.PasskeyCredential
		transportsRaw string
		createdAt     time.Time
		lastUsed      *time.Time
		revokedAt     *time.Time
	)
	if err := row.Scan(
		&cred.ID, &cred.Actor, &cred.CredentialID, &cred.Alg, &cred.PublicKeyDER,
		&cred.SignCount, &transportsRaw, &cred.Name, &createdAt, &lastUsed, &revokedAt,
	); err != nil {
		return nil, err
	}
	cred.Transports = decodeTransports(transportsRaw)
	cred.CreatedAt = model.NewTime(createdAt)
	cred.LastUsedAt = toModelTimePtr(lastUsed)
	cred.RevokedAt = toModelTimePtr(revokedAt)
	return &cred, nil
}

func scanAuthLink(row pgx.Row) (*model.AuthLink, error) {
	var (
		link      model.AuthLink
		kind      string
		createdAt time.Time
		expiresAt time.Time
		usedAt    *time.Time
		revokedAt *time.Time
	)
	if err := row.Scan(
		&link.ID, &link.Actor, &kind, &link.CreatedBy, &createdAt, &expiresAt, &usedAt, &revokedAt,
	); err != nil {
		return nil, err
	}
	link.Kind = model.AuthLinkKind(kind)
	link.CreatedAt = model.NewTime(createdAt)
	link.ExpiresAt = model.NewTime(expiresAt)
	link.UsedAt = toModelTimePtr(usedAt)
	link.RevokedAt = toModelTimePtr(revokedAt)
	return &link, nil
}

// CreateWebSession inserts a new browser authentication session for an actor.
func (s *Store) CreateWebSession(ctx context.Context, in model.WebSessionInput) (*model.WebSession, error) {
	createdAt := normalizeWebAuthTime(in.Now, s.now)
	expiresAt := in.ExpiresAt.UTC().Truncate(time.Millisecond)
	sess, err := scanWebSession(s.pool.QueryRow(ctx,
		`INSERT INTO web_session (actor_id, session_hash, label, created_at, expires_at)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING `+webSessionCols,
		in.Actor, sha256Hex(in.Secret), in.Label, createdAt, expiresAt,
	))
	if isUniqueViolation(err) {
		return nil, ErrDuplicateKey
	}
	return sess, err
}

// AuthenticateWebSession validates a browser session secret, optionally sliding
// its expiration to extendTo and updating last_used_at.
func (s *Store) AuthenticateWebSession(ctx context.Context, secret string, now, extendTo, renewBefore time.Time) (*model.WebSession, bool, error) {
	now = normalizeWebAuthTime(now, s.now)
	extendTo = extendTo.UTC().Truncate(time.Millisecond)
	renewBefore = renewBefore.UTC().Truncate(time.Millisecond)

	sess, err := scanWebSession(s.pool.QueryRow(ctx,
		`SELECT `+webSessionCols+`
		 FROM web_session
		 WHERE session_hash = $1 AND revoked_at IS NULL`,
		sha256Hex(secret),
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, ErrNotFound
	}
	if err != nil {
		return nil, false, err
	}

	expiresAt := sess.ExpiresAt.Time()
	if !expiresAt.After(now) {
		return nil, false, ErrNotFound
	}

	renewed := expiresAt.Before(renewBefore)
	if renewed {
		tag, err := s.pool.Exec(ctx,
			`UPDATE web_session
			 SET expires_at = $1, last_used_at = $2
			 WHERE id = $3 AND revoked_at IS NULL`,
			extendTo, now, sess.ID,
		)
		if err != nil {
			return nil, false, err
		}
		if tag.RowsAffected() == 0 {
			return nil, false, ErrNotFound
		}
		sess.ExpiresAt = model.NewTime(extendTo)
		mt := model.NewTime(now)
		sess.LastUsedAt = &mt
		return sess, true, nil
	}

	if sess.LastUsedAt == nil || now.Sub(sess.LastUsedAt.Time()) >= tokenUseInterval {
		stale := now.Add(-tokenUseInterval)
		tag, err := s.pool.Exec(ctx,
			`UPDATE web_session
			 SET last_used_at = $1
			 WHERE id = $2 AND revoked_at IS NULL AND (last_used_at IS NULL OR last_used_at <= $3)`,
			now, sess.ID, stale,
		)
		if err != nil {
			return nil, false, err
		}
		if tag.RowsAffected() == 1 {
			mt := model.NewTime(now)
			sess.LastUsedAt = &mt
		}
	}
	return sess, false, nil
}

// RevokeWebSessionBySecret marks the active session matching secret as revoked
// and returns its ID, or (0, nil) if absent or already revoked.
func (s *Store) RevokeWebSessionBySecret(ctx context.Context, secret string, now time.Time) (int64, error) {
	now = normalizeWebAuthTime(now, s.now)
	var id int64
	err := s.pool.QueryRow(ctx,
		`UPDATE web_session
		 SET revoked_at = $2
		 WHERE session_hash = $1 AND revoked_at IS NULL
		 RETURNING id`,
		sha256Hex(secret), now,
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}

// RevokeWebSessionsByActor revokes all active web sessions for actor and
// returns the IDs of the revoked sessions.
func (s *Store) RevokeWebSessionsByActor(ctx context.Context, actor string, now time.Time) ([]int64, error) {
	now = normalizeWebAuthTime(now, s.now)
	rows, err := s.pool.Query(ctx,
		`UPDATE web_session
		 SET revoked_at = $2
		 WHERE actor_id = $1 AND revoked_at IS NULL
		 RETURNING id`,
		actor, now,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// HasAnyWebAuth reports whether at least one active passkey or unexpired web
// session exists.
func (s *Store) HasAnyWebAuth(ctx context.Context, now time.Time) (hasPasskey bool, hasSession bool, err error) {
	now = normalizeWebAuthTime(now, s.now)
	err = s.pool.QueryRow(ctx,
		`SELECT
			EXISTS (SELECT 1 FROM webauthn_credential WHERE revoked_at IS NULL),
			EXISTS (SELECT 1 FROM web_session WHERE revoked_at IS NULL AND expires_at > $1)`,
		now,
	).Scan(&hasPasskey, &hasSession)
	return hasPasskey, hasSession, err
}

// CreatePasskey stores a new WebAuthn passkey credential for an actor.
func (s *Store) CreatePasskey(ctx context.Context, in model.PasskeyInput) (*model.PasskeyCredential, error) {
	createdAt := normalizeWebAuthTime(in.Now, s.now)
	cred, err := scanPasskey(s.pool.QueryRow(ctx,
		`INSERT INTO webauthn_credential (
			actor_id, credential_id, alg, public_key_der, sign_count, transports, name, created_at
		 )
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		 RETURNING `+passkeyCols,
		in.Actor, in.CredentialID, in.Alg, in.PublicKeyDER, in.SignCount,
		encodeTransports(in.Transports), in.Name, createdAt,
	))
	if isUniqueViolation(err) {
		return nil, ErrDuplicateKey
	}
	return cred, err
}

// GetActivePasskeyByCredentialID looks up an unrevoked passkey by credential ID.
func (s *Store) GetActivePasskeyByCredentialID(ctx context.Context, credentialID string) (*model.PasskeyCredential, error) {
	cred, err := scanPasskey(s.pool.QueryRow(ctx,
		`SELECT `+passkeyCols+`
		 FROM webauthn_credential
		 WHERE credential_id = $1 AND revoked_at IS NULL`,
		credentialID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return cred, err
}

// UpdatePasskeyUsage records a passkey assertion's updated sign count and time.
func (s *Store) UpdatePasskeyUsage(ctx context.Context, id int64, signCount int64, now time.Time) error {
	now = normalizeWebAuthTime(now, s.now)
	tag, err := s.pool.Exec(ctx,
		`UPDATE webauthn_credential
		 SET sign_count = $2, last_used_at = $3
		 WHERE id = $1 AND revoked_at IS NULL`,
		id, signCount, now,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListActivePasskeys returns public summaries of all active passkeys for actor.
func (s *Store) ListActivePasskeys(ctx context.Context, actor string) ([]model.PasskeySummary, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, actor_id, credential_id, name, transports, created_at, last_used_at
		 FROM webauthn_credential
		 WHERE actor_id = $1 AND revoked_at IS NULL
		 ORDER BY id ASC`,
		actor,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []model.PasskeySummary{}
	for rows.Next() {
		var (
			item          model.PasskeySummary
			transportsRaw string
			createdAt     time.Time
			lastUsed      *time.Time
		)
		if err := rows.Scan(
			&item.ID, &item.Actor, &item.CredentialID, &item.Name, &transportsRaw, &createdAt, &lastUsed,
		); err != nil {
			return nil, err
		}
		item.Transports = decodeTransports(transportsRaw)
		item.CreatedAt = model.NewTime(createdAt)
		item.LastUsedAt = toModelTimePtr(lastUsed)
		items = append(items, item)
	}
	return items, rows.Err()
}

// RevokePasskey revokes an active passkey owned by actor.
func (s *Store) RevokePasskey(ctx context.Context, actor string, id int64, now time.Time) error {
	now = normalizeWebAuthTime(now, s.now)
	tag, err := s.pool.Exec(ctx,
		`UPDATE webauthn_credential
		 SET revoked_at = $3
		 WHERE id = $1 AND actor_id = $2 AND revoked_at IS NULL`,
		id, actor, now,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateAuthLink inserts a new one-time authentication link record.
func (s *Store) CreateAuthLink(ctx context.Context, in model.AuthLinkInput) (*model.AuthLink, error) {
	createdAt := normalizeWebAuthTime(in.Now, s.now)
	expiresAt := in.ExpiresAt.UTC().Truncate(time.Millisecond)
	link, err := scanAuthLink(s.pool.QueryRow(ctx,
		`INSERT INTO auth_link (actor_id, code_hash, kind, created_by, created_at, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 RETURNING `+authLinkCols,
		in.Actor, sha256Hex(in.Secret), string(in.Kind), in.CreatedBy, createdAt, expiresAt,
	))
	if isUniqueViolation(err) {
		return nil, ErrDuplicateKey
	}
	return link, err
}

// HasActiveSetupLink reports whether an unused, unrevoked, unexpired setup link
// currently exists.
func (s *Store) HasActiveSetupLink(ctx context.Context, now time.Time) (bool, error) {
	now = normalizeWebAuthTime(now, s.now)
	var exists bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (
			SELECT 1
			FROM auth_link
			WHERE kind = 'setup' AND used_at IS NULL AND revoked_at IS NULL AND expires_at > $1
		 )`,
		now,
	).Scan(&exists)
	return exists, err
}

// ConsumeAuthLink atomically consumes a single active authentication link.
func (s *Store) ConsumeAuthLink(ctx context.Context, secret string, now time.Time) (*model.AuthLink, error) {
	now = normalizeWebAuthTime(now, s.now)
	link, err := scanAuthLink(s.pool.QueryRow(ctx,
		`UPDATE auth_link
		 SET used_at = $2
		 WHERE code_hash = $1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at > $2
		 RETURNING `+authLinkCols,
		sha256Hex(secret), now,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return link, err
}
