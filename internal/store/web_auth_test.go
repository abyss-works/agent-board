package store

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
)

func webAuthStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	s := openTest(t)
	ctx := t.Context()
	if err := s.EnsureActors(ctx, []model.Actor{
		{ID: "alice", Kind: model.ActorUser},
		{ID: "bob", Kind: model.ActorUser},
	}); err != nil {
		t.Fatalf("EnsureActors: %v", err)
	}
	return s, ctx
}

func TestWebAuthMigrationSchema(t *testing.T) {
	s, ctx := webAuthStore(t)

	var version int
	if err := s.db.QueryRowContext(ctx, `pragma user_version`).Scan(&version); err != nil {
		t.Fatalf("pragma user_version: %v", err)
	}
	if version != 27 || SchemaVersion != 27 {
		t.Fatalf("user_version = %d, SchemaVersion = %d, want 27", version, SchemaVersion)
	}

	for _, table := range []string{"web_session", "webauthn_credential", "auth_link"} {
		var n int
		if err := s.db.QueryRowContext(ctx, `select count(*) from sqlite_master where type = 'table' and name = ?`, table).Scan(&n); err != nil {
			t.Fatalf("check table %s: %v", table, err)
		}
		if n != 1 {
			t.Errorf("table %s missing", table)
		}
	}

	for _, idx := range []string{"web_session_actor", "webauthn_credential_actor", "auth_link_actor"} {
		var n int
		if err := s.db.QueryRowContext(ctx, `select count(*) from sqlite_master where type = 'index' and name = ?`, idx).Scan(&n); err != nil {
			t.Fatalf("check index %s: %v", idx, err)
		}
		if n != 1 {
			t.Errorf("index %s missing", idx)
		}
	}

	// auth_link kind check constraint rejects unsupported kinds.
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	if _, err := s.CreateAuthLink(ctx, model.AuthLinkInput{
		Actor:     "alice",
		Secret:    "agbl_invalid_kind",
		Kind:      model.AuthLinkKind("invalid"),
		CreatedBy: "alice",
		Now:       now,
		ExpiresAt: now.Add(time.Hour),
	}); err == nil {
		t.Error("expected CHECK constraint error for invalid auth_link kind")
	}
}

func TestWebAuthSessionCreateAndAuthenticate(t *testing.T) {
	s, ctx := webAuthStore(t)
	base := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	exp := base.Add(90 * 24 * time.Hour)

	ws, err := s.CreateWebSession(ctx, model.WebSessionInput{
		Actor:     "alice",
		Secret:    "agbs_secret_one",
		Label:     "workstation",
		Now:       base,
		ExpiresAt: exp,
	})
	if err != nil {
		t.Fatalf("CreateWebSession: %v", err)
	}
	if ws.ID < 1 || ws.Actor != "alice" || ws.Label != "workstation" {
		t.Fatalf("unexpected session: %+v", ws)
	}
	if ws.CreatedAt != model.NewTime(base) || ws.ExpiresAt != model.NewTime(exp) {
		t.Fatalf("timestamps = (%v, %v), want (%v, %v)", ws.CreatedAt, ws.ExpiresAt, model.NewTime(base), model.NewTime(exp))
	}
	if ws.LastUsedAt != nil || ws.RevokedAt != nil {
		t.Fatalf("expected nil last_used_at and revoked_at: %+v", ws)
	}

	// Only the SHA-256 hex digest is stored, never the plaintext secret.
	var storedHash string
	if err := s.db.QueryRowContext(ctx, `select session_hash from web_session where id = ?`, ws.ID).Scan(&storedHash); err != nil {
		t.Fatalf("select session_hash: %v", err)
	}
	if storedHash == "agbs_secret_one" || storedHash != hashToken("agbs_secret_one") || len(storedHash) != 64 {
		t.Fatalf("session_hash = %q, want SHA-256 hex of secret", storedHash)
	}

	// Undeclared actor fails foreign key constraint.
	if _, err := s.CreateWebSession(ctx, model.WebSessionInput{
		Actor:     "unknown",
		Secret:    "agbs_unknown",
		Now:       base,
		ExpiresAt: exp,
	}); err == nil {
		t.Error("expected error for undeclared actor")
	}

	// Unknown secret returns ErrNotFound.
	if _, _, err := s.AuthenticateWebSession(ctx, "agbs_missing", base, exp, base.Add(60*24*time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown secret err = %v, want ErrNotFound", err)
	}

	// First authentication sets last_used_at without renewing.
	t1 := base.Add(10 * time.Second)
	got, renewed, err := s.AuthenticateWebSession(ctx, "agbs_secret_one", t1, t1.Add(90*24*time.Hour), t1.Add(60*24*time.Hour))
	if err != nil {
		t.Fatalf("first AuthenticateWebSession: %v", err)
	}
	if renewed {
		t.Error("expected renewed = false when remaining lifetime >= renewBefore")
	}
	if got.LastUsedAt == nil || *got.LastUsedAt != model.NewTime(t1) {
		t.Fatalf("last_used_at = %v, want %v", got.LastUsedAt, model.NewTime(t1))
	}
	if got.ExpiresAt != model.NewTime(exp) {
		t.Fatalf("expires_at = %v, want %v", got.ExpiresAt, model.NewTime(exp))
	}

	// Auth within < 1 minute does not update last_used_at.
	t2 := t1.Add(30 * time.Second)
	got, renewed, err = s.AuthenticateWebSession(ctx, "agbs_secret_one", t2, t2.Add(90*24*time.Hour), t2.Add(60*24*time.Hour))
	if err != nil {
		t.Fatalf("second AuthenticateWebSession: %v", err)
	}
	if renewed {
		t.Error("expected renewed = false")
	}
	if got.LastUsedAt == nil || *got.LastUsedAt != model.NewTime(t1) {
		t.Fatalf("last_used_at = %v, want unchanged %v", got.LastUsedAt, model.NewTime(t1))
	}

	// Auth at >= 1 minute updates last_used_at without renewing.
	t3 := t1.Add(time.Minute)
	got, renewed, err = s.AuthenticateWebSession(ctx, "agbs_secret_one", t3, t3.Add(90*24*time.Hour), t3.Add(60*24*time.Hour))
	if err != nil {
		t.Fatalf("third AuthenticateWebSession: %v", err)
	}
	if renewed {
		t.Error("expected renewed = false")
	}
	if got.LastUsedAt == nil || *got.LastUsedAt != model.NewTime(t3) {
		t.Fatalf("last_used_at = %v, want %v", got.LastUsedAt, model.NewTime(t3))
	}

	// Boundary: expires_at == renewBefore does not renew.
	tBoundary := exp.Add(-60 * 24 * time.Hour)
	got, renewed, err = s.AuthenticateWebSession(ctx, "agbs_secret_one", tBoundary, tBoundary.Add(90*24*time.Hour), exp)
	if err != nil {
		t.Fatalf("boundary AuthenticateWebSession: %v", err)
	}
	if renewed {
		t.Error("expected renewed = false when expires_at == renewBefore")
	}

	// When expires_at < renewBefore (even within < 1m of last_used_at), both expires_at and last_used_at update.
	tRenew := tBoundary.Add(10 * time.Second)
	newExp := tRenew.Add(90 * 24 * time.Hour)
	got, renewed, err = s.AuthenticateWebSession(ctx, "agbs_secret_one", tRenew, newExp, tRenew.Add(60*24*time.Hour))
	if err != nil {
		t.Fatalf("renew AuthenticateWebSession: %v", err)
	}
	if !renewed {
		t.Error("expected renewed = true when expires_at < renewBefore")
	}
	if got.ExpiresAt != model.NewTime(newExp) {
		t.Fatalf("expires_at = %v, want %v", got.ExpiresAt, model.NewTime(newExp))
	}
	if got.LastUsedAt == nil || *got.LastUsedAt != model.NewTime(tRenew) {
		t.Fatalf("last_used_at = %v, want %v", got.LastUsedAt, model.NewTime(tRenew))
	}

	// Verify DB persisted renewed timestamps.
	var dbExp, dbLast string
	if err := s.db.QueryRowContext(ctx, `select expires_at, last_used_at from web_session where id = ?`, ws.ID).Scan(&dbExp, &dbLast); err != nil {
		t.Fatalf("read persisted session: %v", err)
	}
	if dbExp != model.NewTime(newExp).String() || dbLast != model.NewTime(tRenew).String() {
		t.Fatalf("db (expires_at, last_used_at) = (%s, %s), want (%s, %s)", dbExp, dbLast, model.NewTime(newExp).String(), model.NewTime(tRenew).String())
	}

	// Expired boundary: now == expires_at and now > expires_at both return ErrNotFound.
	if _, _, err := s.AuthenticateWebSession(ctx, "agbs_secret_one", newExp, newExp.Add(time.Hour), newExp.Add(time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Errorf("exact expiry err = %v, want ErrNotFound", err)
	}
	if _, _, err := s.AuthenticateWebSession(ctx, "agbs_secret_one", newExp.Add(time.Millisecond), newExp.Add(time.Hour), newExp.Add(time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Errorf("past expiry err = %v, want ErrNotFound", err)
	}
}

func TestWebAuthSessionRevoke(t *testing.T) {
	s, ctx := webAuthStore(t)
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	exp := now.Add(24 * time.Hour)

	s1, err := s.CreateWebSession(ctx, model.WebSessionInput{Actor: "alice", Secret: "agbs_a1", Now: now, ExpiresAt: exp})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := s.CreateWebSession(ctx, model.WebSessionInput{Actor: "alice", Secret: "agbs_a2", Now: now, ExpiresAt: exp})
	if err != nil {
		t.Fatal(err)
	}
	s3, err := s.CreateWebSession(ctx, model.WebSessionInput{Actor: "alice", Secret: "agbs_a3", Now: now, ExpiresAt: exp})
	if err != nil {
		t.Fatal(err)
	}
	bobSess, err := s.CreateWebSession(ctx, model.WebSessionInput{Actor: "bob", Secret: "agbs_b1", Now: now, ExpiresAt: exp})
	if err != nil {
		t.Fatal(err)
	}

	// RevokeWebSessionBySecret revokes an active session and returns its ID.
	revTime := now.Add(5 * time.Minute)
	revID, err := s.RevokeWebSessionBySecret(ctx, "agbs_a1", revTime)
	if err != nil {
		t.Fatalf("RevokeWebSessionBySecret: %v", err)
	}
	if revID != s1.ID {
		t.Fatalf("revoked id = %d, want %d", revID, s1.ID)
	}

	// Repeating revoke on already-revoked or unknown secret returns (0, nil).
	if id, err := s.RevokeWebSessionBySecret(ctx, "agbs_a1", revTime.Add(time.Minute)); err != nil || id != 0 {
		t.Fatalf("repeat revoke = (%d, %v), want (0, nil)", id, err)
	}
	if id, err := s.RevokeWebSessionBySecret(ctx, "agbs_unknown", revTime); err != nil || id != 0 {
		t.Fatalf("unknown revoke = (%d, %v), want (0, nil)", id, err)
	}

	// Revoked session can no longer authenticate.
	if _, _, err := s.AuthenticateWebSession(ctx, "agbs_a1", revTime, exp, exp); !errors.Is(err, ErrNotFound) {
		t.Errorf("authenticate revoked session err = %v, want ErrNotFound", err)
	}

	// RevokeWebSessionsByActor revokes remaining active sessions for alice only.
	revIDs, err := s.RevokeWebSessionsByActor(ctx, "alice", revTime.Add(time.Minute))
	if err != nil {
		t.Fatalf("RevokeWebSessionsByActor: %v", err)
	}
	if want := []int64{s2.ID, s3.ID}; !reflect.DeepEqual(revIDs, want) {
		t.Fatalf("revoked ids = %v, want %v", revIDs, want)
	}

	// Calling again for alice returns empty slice without error.
	again, err := s.RevokeWebSessionsByActor(ctx, "alice", revTime.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("second RevokeWebSessionsByActor: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second revoke ids = %v, want empty", again)
	}

	// Bob's session remains active.
	gotBob, _, err := s.AuthenticateWebSession(ctx, "agbs_b1", revTime.Add(2*time.Minute), exp, now)
	if err != nil || gotBob.ID != bobSess.ID {
		t.Fatalf("bob session affected: got=%+v err=%v", gotBob, err)
	}
}

func TestWebAuthHasAnyWebAuth(t *testing.T) {
	s, ctx := webAuthStore(t)
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	hasP, hasS, err := s.HasAnyWebAuth(ctx, now)
	if err != nil {
		t.Fatalf("HasAnyWebAuth empty: %v", err)
	}
	if hasP || hasS {
		t.Fatalf("empty = (%v, %v), want (false, false)", hasP, hasS)
	}

	// Add an active session.
	exp := now.Add(time.Hour)
	if _, err := s.CreateWebSession(ctx, model.WebSessionInput{
		Actor:     "alice",
		Secret:    "agbs_live",
		Now:       now,
		ExpiresAt: exp,
	}); err != nil {
		t.Fatal(err)
	}
	hasP, hasS, err = s.HasAnyWebAuth(ctx, now)
	if err != nil || hasP || !hasS {
		t.Fatalf("with active session = (%v, %v, %v), want (false, true, nil)", hasP, hasS, err)
	}

	// At exact expiry, session is no longer active.
	hasP, hasS, err = s.HasAnyWebAuth(ctx, exp)
	if err != nil || hasP || hasS {
		t.Fatalf("at exact expiry = (%v, %v, %v), want (false, false, nil)", hasP, hasS, err)
	}

	// Add an active passkey.
	pk, err := s.CreatePasskey(ctx, model.PasskeyInput{
		Actor:        "alice",
		CredentialID: "cred-1",
		Alg:          -7,
		PublicKeyDER: []byte{0x30, 0x59},
		Name:         "Laptop",
		Now:          now,
	})
	if err != nil {
		t.Fatal(err)
	}
	hasP, hasS, err = s.HasAnyWebAuth(ctx, now)
	if err != nil || !hasP || !hasS {
		t.Fatalf("with both = (%v, %v, %v), want (true, true, nil)", hasP, hasS, err)
	}

	// Revoke session: only passkey remains.
	if _, err := s.RevokeWebSessionBySecret(ctx, "agbs_live", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	hasP, hasS, err = s.HasAnyWebAuth(ctx, now.Add(time.Minute))
	if err != nil || !hasP || hasS {
		t.Fatalf("after session revoke = (%v, %v, %v), want (true, false, nil)", hasP, hasS, err)
	}

	// Revoke passkey: neither remains.
	if err := s.RevokePasskey(ctx, "alice", pk.ID, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	hasP, hasS, err = s.HasAnyWebAuth(ctx, now.Add(2*time.Minute))
	if err != nil || hasP || hasS {
		t.Fatalf("after passkey revoke = (%v, %v, %v), want (false, false, nil)", hasP, hasS, err)
	}
}

func TestWebAuthPasskeyCRUD(t *testing.T) {
	s, ctx := webAuthStore(t)
	t0 := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)

	// Empty list must be non-nil.
	emptyList, err := s.ListActivePasskeys(ctx, "alice")
	if err != nil {
		t.Fatalf("ListActivePasskeys empty: %v", err)
	}
	if emptyList == nil || len(emptyList) != 0 {
		t.Fatalf("empty list = %#v, want non-nil empty slice", emptyList)
	}

	der := []byte{0x30, 0x59, 0x30, 0x13, 0x06, 0x07}
	p1, err := s.CreatePasskey(ctx, model.PasskeyInput{
		Actor:        "alice",
		CredentialID: "cred-alpha",
		Alg:          -7,
		PublicKeyDER: der,
		SignCount:    3,
		Transports:   []string{"usb", "", "  ", "internal"},
		Name:         "Key One",
		Now:          t0.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("CreatePasskey p1: %v", err)
	}
	if p1.ID < 1 || p1.Actor != "alice" || p1.CredentialID != "cred-alpha" || p1.Alg != -7 || p1.SignCount != 3 || p1.Name != "Key One" {
		t.Fatalf("unexpected p1: %+v", p1)
	}
	if !bytes.Equal(p1.PublicKeyDER, der) {
		t.Fatalf("PublicKeyDER = %x, want %x", p1.PublicKeyDER, der)
	}
	if !reflect.DeepEqual(p1.Transports, []string{"usb", "internal"}) {
		t.Fatalf("Transports = %#v, want [usb internal]", p1.Transports)
	}
	if p1.CreatedAt != model.NewTime(t0.Add(time.Minute)) || p1.LastUsedAt != nil || p1.RevokedAt != nil {
		t.Fatalf("unexpected timestamps: %+v", p1)
	}

	// Verify serialized transports in DB stripped empty items.
	var rawTransports string
	if err := s.db.QueryRowContext(ctx, `select transports from webauthn_credential where id = ?`, p1.ID).Scan(&rawTransports); err != nil {
		t.Fatal(err)
	}
	if rawTransports != "usb,internal" {
		t.Fatalf("stored transports = %q, want %q", rawTransports, "usb,internal")
	}

	// Duplicate credential_id returns ErrDuplicateKey.
	if _, err := s.CreatePasskey(ctx, model.PasskeyInput{
		Actor:        "bob",
		CredentialID: "cred-alpha",
		Alg:          -7,
		PublicKeyDER: der,
		Now:          t0,
	}); !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("duplicate credential_id err = %v, want ErrDuplicateKey", err)
	}

	// Create earlier and same-timestamp passkeys to verify ORDER BY created_at ASC, id ASC.
	pEarlier, err := s.CreatePasskey(ctx, model.PasskeyInput{
		Actor:        "alice",
		CredentialID: "cred-earlier",
		Alg:          -257,
		PublicKeyDER: []byte{0x01, 0x02},
		Name:         "Earlier",
		Now:          t0,
	})
	if err != nil {
		t.Fatal(err)
	}
	pTie, err := s.CreatePasskey(ctx, model.PasskeyInput{
		Actor:        "alice",
		CredentialID: "cred-tie",
		Alg:          -7,
		PublicKeyDER: []byte{0x03, 0x04},
		Name:         "Tie",
		Now:          t0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePasskey(ctx, model.PasskeyInput{
		Actor:        "bob",
		CredentialID: "cred-bob",
		Alg:          -7,
		PublicKeyDER: []byte{0x05},
		Name:         "Bob Key",
		Now:          t0,
	}); err != nil {
		t.Fatal(err)
	}

	// GetActivePasskeyByCredentialID returns matching credential or ErrNotFound.
	gotP1, err := s.GetActivePasskeyByCredentialID(ctx, "cred-alpha")
	if err != nil {
		t.Fatalf("GetActivePasskeyByCredentialID: %v", err)
	}
	if gotP1.ID != p1.ID || !bytes.Equal(gotP1.PublicKeyDER, der) {
		t.Fatalf("got = %+v, want ID=%d", gotP1, p1.ID)
	}
	if _, err := s.GetActivePasskeyByCredentialID(ctx, "cred-missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing cred err = %v, want ErrNotFound", err)
	}

	// UpdatePasskeyUsage updates sign_count and last_used_at.
	usedAt := t0.Add(10 * time.Minute)
	if err := s.UpdatePasskeyUsage(ctx, p1.ID, 42, usedAt); err != nil {
		t.Fatalf("UpdatePasskeyUsage: %v", err)
	}
	gotP1, err = s.GetActivePasskeyByCredentialID(ctx, "cred-alpha")
	if err != nil {
		t.Fatal(err)
	}
	if gotP1.SignCount != 42 || gotP1.LastUsedAt == nil || *gotP1.LastUsedAt != model.NewTime(usedAt) {
		t.Fatalf("after usage update: sign_count=%d last_used_at=%v", gotP1.SignCount, gotP1.LastUsedAt)
	}
	if err := s.UpdatePasskeyUsage(ctx, 99999, 1, usedAt); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdatePasskeyUsage missing err = %v, want ErrNotFound", err)
	}

	// ListActivePasskeys returns alice's passkeys ordered by created_at ASC, id ASC.
	list, err := s.ListActivePasskeys(ctx, "alice")
	if err != nil {
		t.Fatalf("ListActivePasskeys: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("len(list) = %d, want 3", len(list))
	}
	gotIDs := []int64{list[0].ID, list[1].ID, list[2].ID}
	wantIDs := []int64{pEarlier.ID, pTie.ID, p1.ID}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("order ids = %v, want %v", gotIDs, wantIDs)
	}
	if list[2].LastUsedAt == nil || *list[2].LastUsedAt != model.NewTime(usedAt) {
		t.Fatalf("summary last_used_at = %v, want %v", list[2].LastUsedAt, model.NewTime(usedAt))
	}
	if !reflect.DeepEqual(list[2].Transports, []string{"usb", "internal"}) {
		t.Fatalf("summary transports = %#v, want [usb internal]", list[2].Transports)
	}

	// RevokePasskey enforces actor ownership.
	revAt := t0.Add(20 * time.Minute)
	if err := s.RevokePasskey(ctx, "bob", p1.ID, revAt); !errors.Is(err, ErrNotFound) {
		t.Errorf("wrong actor RevokePasskey err = %v, want ErrNotFound", err)
	}
	if err := s.RevokePasskey(ctx, "alice", p1.ID, revAt); err != nil {
		t.Fatalf("RevokePasskey: %v", err)
	}
	// Repeating revoke, getting active, or updating usage on revoked passkey returns ErrNotFound.
	if err := s.RevokePasskey(ctx, "alice", p1.ID, revAt); !errors.Is(err, ErrNotFound) {
		t.Errorf("repeat RevokePasskey err = %v, want ErrNotFound", err)
	}
	if _, err := s.GetActivePasskeyByCredentialID(ctx, "cred-alpha"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetActivePasskeyByCredentialID revoked err = %v, want ErrNotFound", err)
	}
	if err := s.UpdatePasskeyUsage(ctx, p1.ID, 43, revAt); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdatePasskeyUsage revoked err = %v, want ErrNotFound", err)
	}
	// Re-inserting revoked credential_id still hits UNIQUE constraint -> ErrDuplicateKey.
	if _, err := s.CreatePasskey(ctx, model.PasskeyInput{
		Actor:        "alice",
		CredentialID: "cred-alpha",
		Alg:          -7,
		PublicKeyDER: der,
		Now:          revAt,
	}); !errors.Is(err, ErrDuplicateKey) {
		t.Errorf("re-create revoked credential_id err = %v, want ErrDuplicateKey", err)
	}

	// ListActivePasskeys excludes revoked passkey.
	list, err = s.ListActivePasskeys(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != pEarlier.ID || list[1].ID != pTie.ID {
		t.Fatalf("active list after revoke = %+v", list)
	}
}

func TestWebAuthLinkCreateHasSetupAndConsume(t *testing.T) {
	s, ctx := webAuthStore(t)
	now := time.Date(2026, 5, 1, 14, 0, 0, 0, time.UTC)

	hasSetup, err := s.HasActiveSetupLink(ctx, now)
	if err != nil || hasSetup {
		t.Fatalf("empty HasActiveSetupLink = (%v, %v), want (false, nil)", hasSetup, err)
	}

	// Invite and login links do not satisfy HasActiveSetupLink.
	invite, err := s.CreateAuthLink(ctx, model.AuthLinkInput{
		Actor:     "bob",
		Secret:    "agbl_invite_1",
		Kind:      model.AuthLinkInvite,
		CreatedBy: "alice",
		Now:       now,
		ExpiresAt: now.Add(15 * time.Minute),
	})
	if err != nil {
		t.Fatalf("CreateAuthLink invite: %v", err)
	}
	if invite.ID < 1 || invite.Actor != "bob" || invite.Kind != model.AuthLinkInvite || invite.CreatedBy != "alice" || invite.UsedAt != nil || invite.RevokedAt != nil {
		t.Fatalf("unexpected invite link: %+v", invite)
	}

	// Verify code_hash stores SHA-256 hex, not plaintext.
	var storedHash string
	if err := s.db.QueryRowContext(ctx, `select code_hash from auth_link where id = ?`, invite.ID).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	if storedHash == "agbl_invite_1" || storedHash != hashToken("agbl_invite_1") || len(storedHash) != 64 {
		t.Fatalf("code_hash = %q, want SHA-256 hex", storedHash)
	}

	if _, err := s.CreateAuthLink(ctx, model.AuthLinkInput{
		Actor:     "alice",
		Secret:    "agbl_login_1",
		Kind:      model.AuthLinkLogin,
		CreatedBy: "alice",
		Now:       now,
		ExpiresAt: now.Add(15 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	hasSetup, err = s.HasActiveSetupLink(ctx, now)
	if err != nil || hasSetup {
		t.Fatalf("non-setup links HasActiveSetupLink = (%v, %v), want (false, nil)", hasSetup, err)
	}

	// Create a setup link.
	setupExp := now.Add(24 * time.Hour)
	setupLink, err := s.CreateAuthLink(ctx, model.AuthLinkInput{
		Actor:     "alice",
		Secret:    "agbl_setup_1",
		Kind:      model.AuthLinkSetup,
		CreatedBy: "alice",
		Now:       now,
		ExpiresAt: setupExp,
	})
	if err != nil {
		t.Fatalf("CreateAuthLink setup: %v", err)
	}
	hasSetup, err = s.HasActiveSetupLink(ctx, now)
	if err != nil || !hasSetup {
		t.Fatalf("active setup HasActiveSetupLink = (%v, %v), want (true, nil)", hasSetup, err)
	}
	// At exact expiry, setup link is no longer active.
	hasSetup, err = s.HasActiveSetupLink(ctx, setupExp)
	if err != nil || hasSetup {
		t.Fatalf("expired setup HasActiveSetupLink = (%v, %v), want (false, nil)", hasSetup, err)
	}

	// Expired link cannot be consumed.
	if _, err := s.ConsumeAuthLink(ctx, "agbl_setup_1", setupExp); !errors.Is(err, ErrNotFound) {
		t.Errorf("consume at exact expiry err = %v, want ErrNotFound", err)
	}

	// Consume setup link once: succeeds and marks used_at.
	consumeAt := now.Add(5 * time.Minute)
	consumed, err := s.ConsumeAuthLink(ctx, "agbl_setup_1", consumeAt)
	if err != nil {
		t.Fatalf("ConsumeAuthLink: %v", err)
	}
	if consumed.ID != setupLink.ID || consumed.Kind != model.AuthLinkSetup || consumed.UsedAt == nil || *consumed.UsedAt != model.NewTime(consumeAt) {
		t.Fatalf("unexpected consumed link: %+v", consumed)
	}

	// Setup link is no longer active after consumption.
	hasSetup, err = s.HasActiveSetupLink(ctx, consumeAt)
	if err != nil || hasSetup {
		t.Fatalf("consumed setup HasActiveSetupLink = (%v, %v), want (false, nil)", hasSetup, err)
	}

	// Re-consuming the same link returns ErrNotFound.
	if _, err := s.ConsumeAuthLink(ctx, "agbl_setup_1", consumeAt.Add(time.Second)); !errors.Is(err, ErrNotFound) {
		t.Errorf("second ConsumeAuthLink err = %v, want ErrNotFound", err)
	}

	// Unknown secret returns ErrNotFound.
	if _, err := s.ConsumeAuthLink(ctx, "agbl_unknown", consumeAt); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown ConsumeAuthLink err = %v, want ErrNotFound", err)
	}

	// Revoked link cannot be consumed and does not count as active setup link.
	revokedSetup, err := s.CreateAuthLink(ctx, model.AuthLinkInput{
		Actor:     "alice",
		Secret:    "agbl_setup_revoked",
		Kind:      model.AuthLinkSetup,
		CreatedBy: "alice",
		Now:       now,
		ExpiresAt: setupExp,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `update auth_link set revoked_at = ? where id = ?`, model.NewTime(now).String(), revokedSetup.ID); err != nil {
		t.Fatal(err)
	}
	hasSetup, err = s.HasActiveSetupLink(ctx, now)
	if err != nil || hasSetup {
		t.Fatalf("revoked setup HasActiveSetupLink = (%v, %v), want (false, nil)", hasSetup, err)
	}
	if _, err := s.ConsumeAuthLink(ctx, "agbl_setup_revoked", now.Add(time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Errorf("consume revoked link err = %v, want ErrNotFound", err)
	}
}

func TestWebAuthLinkConsumeConcurrentSingleWinner(t *testing.T) {
	s, ctx := webAuthStore(t)
	now := time.Date(2026, 5, 1, 15, 0, 0, 0, time.UTC)

	if _, err := s.CreateAuthLink(ctx, model.AuthLinkInput{
		Actor:     "alice",
		Secret:    "agbl_race_secret",
		Kind:      model.AuthLinkLogin,
		CreatedBy: "alice",
		Now:       now,
		ExpiresAt: now.Add(15 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	const workers = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	notFounds := 0
	var unexpected []error

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.ConsumeAuthLink(ctx, "agbl_race_secret", now.Add(time.Minute))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				wins++
			case errors.Is(err, ErrNotFound):
				notFounds++
			default:
				unexpected = append(unexpected, err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if len(unexpected) > 0 {
		t.Fatalf("unexpected errors: %v", unexpected)
	}
	if wins != 1 || notFounds != workers-1 {
		t.Fatalf("wins = %d, notFounds = %d, want 1 and %d", wins, notFounds, workers-1)
	}
}
