package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
)

const (
	webSessionCols = `id, actor_id, label, created_at, expires_at, last_used_at, revoked_at`
	passkeyCols    = `id, actor_id, credential_id, alg, public_key_der, sign_count, transports, name, created_at, last_used_at, revoked_at`
	authLinkCols   = `id, actor_id, kind, created_by, created_at, expires_at, used_at, revoked_at`
)

func isSQLiteUniqueErr(err error) bool {
	if err == nil {
		return false
	}
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		switch coded.Code() {
		case 2067, 1555: // SQLITE_CONSTRAINT_UNIQUE, SQLITE_CONSTRAINT_PRIMARYKEY
			return true
		}
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func encodeTransports(transports []string) string {
	cleaned := make([]string, 0, len(transports))
	for _, t := range transports {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		cleaned = append(cleaned, t)
	}
	return strings.Join(cleaned, ",")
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

func parseNullTime(src sql.NullString) (*model.Time, error) {
	if !src.Valid {
		return nil, nil
	}
	t, err := model.ParseTime(src.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func scanWebSession(sc rowScanner) (*model.WebSession, error) {
	var ws model.WebSession
	var created, expires string
	var lastUsed, revoked sql.NullString
	if err := sc.Scan(&ws.ID, &ws.Actor, &ws.Label, &created, &expires, &lastUsed, &revoked); err != nil {
		return nil, err
	}
	var err error
	if ws.CreatedAt, err = model.ParseTime(created); err != nil {
		return nil, err
	}
	if ws.ExpiresAt, err = model.ParseTime(expires); err != nil {
		return nil, err
	}
	if ws.LastUsedAt, err = parseNullTime(lastUsed); err != nil {
		return nil, err
	}
	if ws.RevokedAt, err = parseNullTime(revoked); err != nil {
		return nil, err
	}
	return &ws, nil
}

func getWebSession(ctx context.Context, q querier, id int64) (*model.WebSession, error) {
	ws, err := scanWebSession(q.QueryRowContext(ctx, `select `+webSessionCols+` from web_session where id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return ws, err
}

func scanPasskey(sc rowScanner) (*model.PasskeyCredential, error) {
	var p model.PasskeyCredential
	var transports, created string
	var lastUsed, revoked sql.NullString
	if err := sc.Scan(
		&p.ID, &p.Actor, &p.CredentialID, &p.Alg, &p.PublicKeyDER,
		&p.SignCount, &transports, &p.Name, &created, &lastUsed, &revoked,
	); err != nil {
		return nil, err
	}
	p.Transports = decodeTransports(transports)
	var err error
	if p.CreatedAt, err = model.ParseTime(created); err != nil {
		return nil, err
	}
	if p.LastUsedAt, err = parseNullTime(lastUsed); err != nil {
		return nil, err
	}
	if p.RevokedAt, err = parseNullTime(revoked); err != nil {
		return nil, err
	}
	return &p, nil
}

func getPasskey(ctx context.Context, q querier, id int64) (*model.PasskeyCredential, error) {
	p, err := scanPasskey(q.QueryRowContext(ctx, `select `+passkeyCols+` from webauthn_credential where id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

func scanAuthLink(sc rowScanner) (*model.AuthLink, error) {
	var l model.AuthLink
	var kind, created, expires string
	var used, revoked sql.NullString
	if err := sc.Scan(&l.ID, &l.Actor, &kind, &l.CreatedBy, &created, &expires, &used, &revoked); err != nil {
		return nil, err
	}
	l.Kind = model.AuthLinkKind(kind)
	var err error
	if l.CreatedAt, err = model.ParseTime(created); err != nil {
		return nil, err
	}
	if l.ExpiresAt, err = model.ParseTime(expires); err != nil {
		return nil, err
	}
	if l.UsedAt, err = parseNullTime(used); err != nil {
		return nil, err
	}
	if l.RevokedAt, err = parseNullTime(revoked); err != nil {
		return nil, err
	}
	return &l, nil
}

func getAuthLink(ctx context.Context, q querier, id int64) (*model.AuthLink, error) {
	l, err := scanAuthLink(q.QueryRowContext(ctx, `select `+authLinkCols+` from auth_link where id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return l, err
}

// CreateWebSession stores a new web session using the SHA-256 hash of in.Secret.
func (s *Store) CreateWebSession(ctx context.Context, in model.WebSessionInput) (*model.WebSession, error) {
	createdAt := model.NewTime(in.Now)
	if in.Now.IsZero() {
		createdAt = s.stamp()
	}
	expiresAt := model.NewTime(in.ExpiresAt)
	var id int64
	err := s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`insert into web_session(actor_id, session_hash, label, created_at, expires_at) values (?, ?, ?, ?, ?)`,
			in.Actor, hashToken(in.Secret), in.Label, createdAt.String(), expiresAt.String(),
		)
		if err != nil {
			if isSQLiteUniqueErr(err) {
				return ErrDuplicateKey
			}
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return nil, err
	}
	return getWebSession(ctx, s.db, id)
}

// AuthenticateWebSession looks up an active, unexpired web session by secret,
// extending its expiration when before renewBefore and updating last_used_at
// when nil, at least one minute old, or renewed.
func (s *Store) AuthenticateWebSession(ctx context.Context, secret string, now, extendTo, renewBefore time.Time) (*model.WebSession, bool, error) {
	ws, err := scanWebSession(s.db.QueryRowContext(ctx,
		`select `+webSessionCols+` from web_session where session_hash = ? and revoked_at is null`,
		hashToken(secret),
	))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, ErrNotFound
	}
	if err != nil {
		return nil, false, err
	}

	nowT := model.NewTime(now)
	if !ws.ExpiresAt.Time().After(nowT.Time()) {
		return nil, false, ErrNotFound
	}

	renewed := ws.ExpiresAt.Before(model.NewTime(renewBefore))
	needTouch := ws.LastUsedAt == nil || nowT.Time().Sub(ws.LastUsedAt.Time()) >= time.Minute || renewed
	if !renewed && !needTouch {
		return ws, false, nil
	}

	extendToT := model.NewTime(extendTo)
	err = s.write(ctx, func(tx *sql.Tx) error {
		var res sql.Result
		var err error
		if renewed {
			res, err = tx.ExecContext(ctx,
				`update web_session set expires_at = ?, last_used_at = ? where id = ? and revoked_at is null`,
				extendToT.String(), nowT.String(), ws.ID,
			)
		} else {
			res, err = tx.ExecContext(ctx,
				`update web_session set last_used_at = ? where id = ? and revoked_at is null`,
				nowT.String(), ws.ID,
			)
		}
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if renewed {
		ws.ExpiresAt = extendToT
	}
	ws.LastUsedAt = &nowT
	return ws, renewed, nil
}

// RevokeWebSessionBySecret revokes the active web session matching secret and
// returns its ID, or (0, nil) when no active session matches.
func (s *Store) RevokeWebSessionBySecret(ctx context.Context, secret string, now time.Time) (int64, error) {
	hash := hashToken(secret)
	nowStr := model.NewTime(now).String()
	var id int64
	err := s.write(ctx, func(tx *sql.Tx) error {
		id = 0
		err := tx.QueryRowContext(ctx,
			`select id from web_session where session_hash = ? and revoked_at is null`, hash,
		).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			`update web_session set revoked_at = ? where id = ? and revoked_at is null`,
			nowStr, id,
		)
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// RevokeWebSessionsByActor revokes all active web sessions for actor and
// returns the revoked session IDs.
func (s *Store) RevokeWebSessionsByActor(ctx context.Context, actor string, now time.Time) ([]int64, error) {
	nowStr := model.NewTime(now).String()
	revokedIDs := []int64{}
	err := s.write(ctx, func(tx *sql.Tx) error {
		revokedIDs = []int64{}
		rows, err := tx.QueryContext(ctx,
			`select id from web_session where actor_id = ? and revoked_at is null order by id asc`, actor,
		)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return err
			}
			revokedIDs = append(revokedIDs, id)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if len(revokedIDs) == 0 {
			return nil
		}
		_, err = tx.ExecContext(ctx,
			`update web_session set revoked_at = ? where actor_id = ? and revoked_at is null`,
			nowStr, actor,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return revokedIDs, nil
}

// HasAnyWebAuth reports whether at least one active passkey and/or active
// unexpired web session exists at now.
func (s *Store) HasAnyWebAuth(ctx context.Context, now time.Time) (hasPasskey bool, hasSession bool, err error) {
	nowStr := model.NewTime(now).String()
	var p, sess int
	err = s.db.QueryRowContext(ctx, `select
		exists(select 1 from webauthn_credential where revoked_at is null),
		exists(select 1 from web_session where revoked_at is null and expires_at > ?)`,
		nowStr,
	).Scan(&p, &sess)
	if err != nil {
		return false, false, err
	}
	return p != 0, sess != 0, nil
}

// CreatePasskey stores a registered WebAuthn passkey credential.
func (s *Store) CreatePasskey(ctx context.Context, in model.PasskeyInput) (*model.PasskeyCredential, error) {
	createdAt := model.NewTime(in.Now)
	if in.Now.IsZero() {
		createdAt = s.stamp()
	}
	transports := encodeTransports(in.Transports)
	var id int64
	err := s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`insert into webauthn_credential(actor_id, credential_id, alg, public_key_der, sign_count, transports, name, created_at)
			 values (?, ?, ?, ?, ?, ?, ?, ?)`,
			in.Actor, in.CredentialID, in.Alg, in.PublicKeyDER, in.SignCount, transports, in.Name, createdAt.String(),
		)
		if err != nil {
			if isSQLiteUniqueErr(err) {
				return ErrDuplicateKey
			}
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return nil, err
	}
	return getPasskey(ctx, s.db, id)
}

// GetActivePasskeyByCredentialID looks up an unrevoked passkey by credential ID.
func (s *Store) GetActivePasskeyByCredentialID(ctx context.Context, credentialID string) (*model.PasskeyCredential, error) {
	p, err := scanPasskey(s.db.QueryRowContext(ctx,
		`select `+passkeyCols+` from webauthn_credential where credential_id = ? and revoked_at is null`,
		credentialID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// UpdatePasskeyUsage updates sign_count and last_used_at for an active passkey.
func (s *Store) UpdatePasskeyUsage(ctx context.Context, id int64, signCount int64, now time.Time) error {
	nowStr := model.NewTime(now).String()
	return s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`update webauthn_credential set sign_count = ?, last_used_at = ? where id = ? and revoked_at is null`,
			signCount, nowStr, id,
		)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// ListActivePasskeys returns the active passkey summaries for actor ordered by
// creation time ascending, then ID ascending.
func (s *Store) ListActivePasskeys(ctx context.Context, actor string) ([]model.PasskeySummary, error) {
	rows, err := s.db.QueryContext(ctx,
		`select id, actor_id, credential_id, name, transports, created_at, last_used_at
		 from webauthn_credential
		 where actor_id = ? and revoked_at is null
		 order by created_at asc, id asc`,
		actor,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []model.PasskeySummary{}
	for rows.Next() {
		var item model.PasskeySummary
		var transports, created string
		var lastUsed sql.NullString
		if err := rows.Scan(
			&item.ID, &item.Actor, &item.CredentialID, &item.Name, &transports, &created, &lastUsed,
		); err != nil {
			return nil, err
		}
		item.Transports = decodeTransports(transports)
		if item.CreatedAt, err = model.ParseTime(created); err != nil {
			return nil, err
		}
		if item.LastUsedAt, err = parseNullTime(lastUsed); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// RevokePasskey marks an active passkey owned by actor as revoked.
func (s *Store) RevokePasskey(ctx context.Context, actor string, id int64, now time.Time) error {
	nowStr := model.NewTime(now).String()
	return s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`update webauthn_credential set revoked_at = ? where id = ? and actor_id = ? and revoked_at is null`,
			nowStr, id, actor,
		)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// CreateAuthLink stores a one-time authentication link using the SHA-256 hash
// of in.Secret.
func (s *Store) CreateAuthLink(ctx context.Context, in model.AuthLinkInput) (*model.AuthLink, error) {
	createdAt := model.NewTime(in.Now)
	if in.Now.IsZero() {
		createdAt = s.stamp()
	}
	expiresAt := model.NewTime(in.ExpiresAt)
	var id int64
	err := s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`insert into auth_link(actor_id, code_hash, kind, created_by, created_at, expires_at)
			 values (?, ?, ?, ?, ?, ?)`,
			in.Actor, hashToken(in.Secret), string(in.Kind), in.CreatedBy, createdAt.String(), expiresAt.String(),
		)
		if err != nil {
			if isSQLiteUniqueErr(err) {
				return ErrDuplicateKey
			}
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return nil, err
	}
	return getAuthLink(ctx, s.db, id)
}

// HasActiveSetupLink reports whether an unused, unrevoked, unexpired setup link
// exists at now.
func (s *Store) HasActiveSetupLink(ctx context.Context, now time.Time) (bool, error) {
	nowStr := model.NewTime(now).String()
	var exists int
	err := s.db.QueryRowContext(ctx,
		`select exists(select 1 from auth_link where kind = 'setup' and used_at is null and revoked_at is null and expires_at > ?)`,
		nowStr,
	).Scan(&exists)
	if err != nil {
		return false, err
	}
	return exists != 0, nil
}

// ConsumeAuthLink atomically marks a valid one-time authentication link as used
// and returns the consumed record, or ErrNotFound if missing, used, revoked, or expired.
func (s *Store) ConsumeAuthLink(ctx context.Context, secret string, now time.Time) (*model.AuthLink, error) {
	nowStr := model.NewTime(now).String()
	codeHash := hashToken(secret)
	var link *model.AuthLink
	err := s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`update auth_link set used_at = ? where code_hash = ? and used_at is null and revoked_at is null and expires_at > ?`,
			nowStr, codeHash, nowStr,
		)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		link, err = scanAuthLink(tx.QueryRowContext(ctx,
			`select `+authLinkCols+` from auth_link where code_hash = ?`, codeHash,
		))
		return err
	})
	if err != nil {
		return nil, err
	}
	return link, nil
}
