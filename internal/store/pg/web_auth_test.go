package pg

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wsk0715/agent-board/internal/model"
)

func TestWebAuthMigrationEmbedded(t *testing.T) {
	body, err := migrationFS.ReadFile("migrations/0005_web_auth.sql")
	if err != nil {
		t.Fatalf("read 0005_web_auth.sql from embedded FS: %v", err)
	}
	sqlText := string(body)
	for _, want := range []string{
		"CREATE TABLE web_session",
		"CREATE INDEX idx_web_session_actor",
		"CREATE TABLE webauthn_credential",
		"CREATE INDEX idx_webauthn_credential_actor",
		"CREATE TABLE auth_link",
		"CREATE INDEX idx_auth_link_actor",
	} {
		if !strings.Contains(sqlText, want) {
			t.Errorf("0005_web_auth.sql missing %q", want)
		}
	}
}

func TestPasskeyTransportCodec(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		raw  string
		want []string
	}{
		{name: "nil", in: nil, raw: "", want: []string{}},
		{name: "empty", in: []string{}, raw: "", want: []string{}},
		{name: "single", in: []string{"internal"}, raw: "internal", want: []string{"internal"}},
		{name: "multiple", in: []string{"internal", "hybrid"}, raw: "internal,hybrid", want: []string{"internal", "hybrid"}},
		{name: "trimmed", in: []string{" usb ", "", "nfc"}, raw: "usb,nfc", want: []string{"usb", "nfc"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			encoded := encodeTransports(tc.in)
			if encoded != tc.raw {
				t.Fatalf("encodeTransports(%v) = %q, want %q", tc.in, encoded, tc.raw)
			}
			decoded := decodeTransports(encoded)
			if decoded == nil {
				t.Fatalf("decodeTransports(%q) returned nil slice, want non-nil", encoded)
			}
			if !reflect.DeepEqual(decoded, tc.want) {
				t.Fatalf("decodeTransports(%q) = %v, want %v", encoded, decoded, tc.want)
			}
		})
	}
}

func TestWebSessionLifecycleAndSlidingRenewal(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	exp := base.Add(90 * 24 * time.Hour)

	hasPasskey, hasSession, err := st.HasAnyWebAuth(ctx, base)
	if err != nil {
		t.Fatalf("HasAnyWebAuth initial: %v", err)
	}
	if hasPasskey || hasSession {
		t.Fatalf("HasAnyWebAuth initial = (%v, %v), want (false, false)", hasPasskey, hasSession)
	}

	secret := model.WebSessionPrefix + "session-secret-1"
	created, err := st.CreateWebSession(ctx, model.WebSessionInput{
		Actor:     "owner",
		Secret:    secret,
		Label:     "desktop browser",
		Now:       base,
		ExpiresAt: exp,
	})
	if err != nil {
		t.Fatalf("CreateWebSession: %v", err)
	}
	if created.ID <= 0 || created.Actor != "owner" || created.Label != "desktop browser" {
		t.Fatalf("created session = %+v", created)
	}
	if !created.CreatedAt.Time().Equal(base) || !created.ExpiresAt.Time().Equal(exp) {
		t.Fatalf("timestamps = (%v, %v), want (%v, %v)", created.CreatedAt, created.ExpiresAt, base, exp)
	}
	if created.LastUsedAt != nil || created.RevokedAt != nil {
		t.Fatalf("expected nil LastUsedAt and RevokedAt, got %+v", created)
	}

	hasPasskey, hasSession, err = st.HasAnyWebAuth(ctx, base)
	if err != nil {
		t.Fatalf("HasAnyWebAuth active: %v", err)
	}
	if hasPasskey || !hasSession {
		t.Fatalf("HasAnyWebAuth active = (%v, %v), want (false, true)", hasPasskey, hasSession)
	}
	// Expired relative to exp returns hasSession=false.
	_, hasSessionAtExp, err := st.HasAnyWebAuth(ctx, exp)
	if err != nil {
		t.Fatalf("HasAnyWebAuth at exp: %v", err)
	}
	if hasSessionAtExp {
		t.Fatalf("HasAnyWebAuth at expiry reported hasSession=true, want false")
	}

	// First authentication sets last_used_at without renewing when expiresAt >= renewBefore.
	t1 := base.Add(10 * time.Second)
	auth1, renewed, err := st.AuthenticateWebSession(ctx, secret, t1, t1.Add(90*24*time.Hour), t1.Add(60*24*time.Hour))
	if err != nil {
		t.Fatalf("AuthenticateWebSession t1: %v", err)
	}
	if renewed {
		t.Fatalf("t1 renewed = true, want false")
	}
	if auth1.LastUsedAt == nil || !auth1.LastUsedAt.Time().Equal(t1) {
		t.Fatalf("t1 LastUsedAt = %v, want %v", auth1.LastUsedAt, t1)
	}
	if !auth1.ExpiresAt.Time().Equal(exp) {
		t.Fatalf("t1 ExpiresAt = %v, want %v", auth1.ExpiresAt, exp)
	}

	// Within 1 minute, last_used_at is throttled and unchanged.
	t2 := t1.Add(30 * time.Second)
	auth2, renewed, err := st.AuthenticateWebSession(ctx, secret, t2, t2.Add(90*24*time.Hour), t2.Add(60*24*time.Hour))
	if err != nil {
		t.Fatalf("AuthenticateWebSession t2: %v", err)
	}
	if renewed {
		t.Fatalf("t2 renewed = true, want false")
	}
	if auth2.LastUsedAt == nil || !auth2.LastUsedAt.Time().Equal(t1) {
		t.Fatalf("t2 LastUsedAt = %v, want throttled %v", auth2.LastUsedAt, t1)
	}

	// After 1 minute, last_used_at advances without renewing.
	t3 := t1.Add(time.Minute)
	auth3, renewed, err := st.AuthenticateWebSession(ctx, secret, t3, t3.Add(90*24*time.Hour), t3.Add(60*24*time.Hour))
	if err != nil {
		t.Fatalf("AuthenticateWebSession t3: %v", err)
	}
	if renewed {
		t.Fatalf("t3 renewed = true, want false")
	}
	if auth3.LastUsedAt == nil || !auth3.LastUsedAt.Time().Equal(t3) {
		t.Fatalf("t3 LastUsedAt = %v, want %v", auth3.LastUsedAt, t3)
	}

	// Within renewal window (expiresAt < renewBefore), session slides to extendTo and updates last_used_at.
	t4 := base.Add(35 * 24 * time.Hour)
	newExp := t4.Add(90 * 24 * time.Hour)
	renewBefore := t4.Add(60 * 24 * time.Hour)
	auth4, renewed, err := st.AuthenticateWebSession(ctx, secret, t4, newExp, renewBefore)
	if err != nil {
		t.Fatalf("AuthenticateWebSession t4: %v", err)
	}
	if !renewed {
		t.Fatalf("t4 renewed = false, want true")
	}
	if !auth4.ExpiresAt.Time().Equal(newExp) {
		t.Fatalf("t4 ExpiresAt = %v, want %v", auth4.ExpiresAt, newExp)
	}
	if auth4.LastUsedAt == nil || !auth4.LastUsedAt.Time().Equal(t4) {
		t.Fatalf("t4 LastUsedAt = %v, want %v", auth4.LastUsedAt, t4)
	}

	// At exact expiration timestamp, authentication fails with ErrNotFound.
	if _, _, err := st.AuthenticateWebSession(ctx, secret, newExp, newExp.Add(time.Hour), newExp); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AuthenticateWebSession at expiry err = %v, want ErrNotFound", err)
	}

	// Revoke by secret returns revoked session ID; repeating or unknown returns (0, nil).
	revokedID, err := st.RevokeWebSessionBySecret(ctx, secret, t4.Add(time.Minute))
	if err != nil {
		t.Fatalf("RevokeWebSessionBySecret: %v", err)
	}
	if revokedID != created.ID {
		t.Fatalf("RevokeWebSessionBySecret id = %d, want %d", revokedID, created.ID)
	}
	repeatID, err := st.RevokeWebSessionBySecret(ctx, secret, t4.Add(2*time.Minute))
	if err != nil || repeatID != 0 {
		t.Fatalf("repeat RevokeWebSessionBySecret = (%d, %v), want (0, nil)", repeatID, err)
	}
	unknownID, err := st.RevokeWebSessionBySecret(ctx, "agbs_nonexistent", t4.Add(2*time.Minute))
	if err != nil || unknownID != 0 {
		t.Fatalf("unknown RevokeWebSessionBySecret = (%d, %v), want (0, nil)", unknownID, err)
	}
	if _, _, err := st.AuthenticateWebSession(ctx, secret, t4.Add(time.Minute), newExp, renewBefore); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AuthenticateWebSession after revoke err = %v, want ErrNotFound", err)
	}

	// RevokeWebSessionsByActor revokes all active sessions for that actor only.
	sA, err := st.CreateWebSession(ctx, model.WebSessionInput{
		Actor:     "owner",
		Secret:    model.WebSessionPrefix + "owner-a",
		Label:     "a",
		Now:       t4,
		ExpiresAt: newExp,
	})
	if err != nil {
		t.Fatalf("CreateWebSession owner-a: %v", err)
	}
	sB, err := st.CreateWebSession(ctx, model.WebSessionInput{
		Actor:     "owner",
		Secret:    model.WebSessionPrefix + "owner-b",
		Label:     "b",
		Now:       t4,
		ExpiresAt: newExp,
	})
	if err != nil {
		t.Fatalf("CreateWebSession owner-b: %v", err)
	}
	workerSecret := model.WebSessionPrefix + "worker-a"
	if _, err := st.CreateWebSession(ctx, model.WebSessionInput{
		Actor:     "worker",
		Secret:    workerSecret,
		Label:     "w",
		Now:       t4,
		ExpiresAt: newExp,
	}); err != nil {
		t.Fatalf("CreateWebSession worker-a: %v", err)
	}

	revokedIDs, err := st.RevokeWebSessionsByActor(ctx, "owner", t4.Add(time.Minute))
	if err != nil {
		t.Fatalf("RevokeWebSessionsByActor: %v", err)
	}
	if len(revokedIDs) != 2 {
		t.Fatalf("RevokeWebSessionsByActor count = %d (%v), want 2", len(revokedIDs), revokedIDs)
	}
	seen := map[int64]bool{}
	for _, id := range revokedIDs {
		seen[id] = true
	}
	if !seen[sA.ID] || !seen[sB.ID] {
		t.Fatalf("RevokeWebSessionsByActor ids = %v, want {%d, %d}", revokedIDs, sA.ID, sB.ID)
	}

	// Worker session remains active.
	if _, _, err := st.AuthenticateWebSession(ctx, workerSecret, t4.Add(time.Minute), newExp, t4); err != nil {
		t.Fatalf("worker session should remain active: %v", err)
	}
}

func TestPasskeyCRUDAndDuplicateRejection(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	// Empty list returns non-nil empty slice.
	empty, err := st.ListActivePasskeys(ctx, "owner")
	if err != nil {
		t.Fatalf("ListActivePasskeys empty: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("ListActivePasskeys empty = %#v, want non-nil empty slice", empty)
	}

	pubKey := []byte{0x30, 0x59, 0x30, 0x13, 0x06, 0x07}
	created, err := st.CreatePasskey(ctx, model.PasskeyInput{
		Actor:        "owner",
		CredentialID: "cred-abc-123",
		Alg:          -7,
		PublicKeyDER: pubKey,
		SignCount:    1,
		Transports:   []string{"internal", "hybrid"},
		Name:         "Laptop Touch ID",
		Now:          base,
	})
	if err != nil {
		t.Fatalf("CreatePasskey: %v", err)
	}
	if created.ID <= 0 || created.Actor != "owner" || created.CredentialID != "cred-abc-123" || created.Alg != -7 || created.SignCount != 1 {
		t.Fatalf("created passkey = %+v", created)
	}
	if !bytes.Equal(created.PublicKeyDER, pubKey) {
		t.Fatalf("PublicKeyDER = %x, want %x", created.PublicKeyDER, pubKey)
	}
	if !reflect.DeepEqual(created.Transports, []string{"internal", "hybrid"}) {
		t.Fatalf("Transports = %v, want [internal hybrid]", created.Transports)
	}

	// Duplicate credential_id returns ErrDuplicateKey.
	if _, err := st.CreatePasskey(ctx, model.PasskeyInput{
		Actor:        "worker",
		CredentialID: "cred-abc-123",
		Alg:          -7,
		PublicKeyDER: pubKey,
		SignCount:    0,
		Now:          base,
	}); !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("duplicate CreatePasskey err = %v, want ErrDuplicateKey", err)
	}

	hasPasskey, hasSession, err := st.HasAnyWebAuth(ctx, base)
	if err != nil {
		t.Fatalf("HasAnyWebAuth with passkey: %v", err)
	}
	if !hasPasskey || hasSession {
		t.Fatalf("HasAnyWebAuth = (%v, %v), want (true, false)", hasPasskey, hasSession)
	}

	// Fetch by credential ID.
	got, err := st.GetActivePasskeyByCredentialID(ctx, "cred-abc-123")
	if err != nil {
		t.Fatalf("GetActivePasskeyByCredentialID: %v", err)
	}
	if got.ID != created.ID || got.Name != "Laptop Touch ID" {
		t.Fatalf("got passkey = %+v", got)
	}
	if _, err := st.GetActivePasskeyByCredentialID(ctx, "missing-cred"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetActivePasskeyByCredentialID missing err = %v, want ErrNotFound", err)
	}

	// Update usage.
	usedAt := base.Add(5 * time.Minute)
	if err := st.UpdatePasskeyUsage(ctx, created.ID, 42, usedAt); err != nil {
		t.Fatalf("UpdatePasskeyUsage: %v", err)
	}
	got, err = st.GetActivePasskeyByCredentialID(ctx, "cred-abc-123")
	if err != nil {
		t.Fatalf("GetActivePasskeyByCredentialID after usage: %v", err)
	}
	if got.SignCount != 42 || got.LastUsedAt == nil || !got.LastUsedAt.Time().Equal(usedAt) {
		t.Fatalf("after usage = %+v, want sign_count=42 last_used_at=%v", got, usedAt)
	}
	if err := st.UpdatePasskeyUsage(ctx, 999999, 1, usedAt); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdatePasskeyUsage missing err = %v, want ErrNotFound", err)
	}

	// List active passkeys.
	list, err := st.ListActivePasskeys(ctx, "owner")
	if err != nil {
		t.Fatalf("ListActivePasskeys: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID || list[0].LastUsedAt == nil || !list[0].LastUsedAt.Time().Equal(usedAt) {
		t.Fatalf("ListActivePasskeys = %+v", list)
	}

	// Wrong actor cannot revoke passkey.
	if err := st.RevokePasskey(ctx, "worker", created.ID, usedAt.Add(time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RevokePasskey wrong actor err = %v, want ErrNotFound", err)
	}

	// Owner revokes passkey; repeat revoke and usage update return ErrNotFound.
	if err := st.RevokePasskey(ctx, "owner", created.ID, usedAt.Add(time.Minute)); err != nil {
		t.Fatalf("RevokePasskey: %v", err)
	}
	if err := st.RevokePasskey(ctx, "owner", created.ID, usedAt.Add(2*time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("repeat RevokePasskey err = %v, want ErrNotFound", err)
	}
	if err := st.UpdatePasskeyUsage(ctx, created.ID, 43, usedAt.Add(2*time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdatePasskeyUsage revoked err = %v, want ErrNotFound", err)
	}
	if _, err := st.GetActivePasskeyByCredentialID(ctx, "cred-abc-123"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetActivePasskeyByCredentialID revoked err = %v, want ErrNotFound", err)
	}
	afterRevoke, err := st.ListActivePasskeys(ctx, "owner")
	if err != nil || afterRevoke == nil || len(afterRevoke) != 0 {
		t.Fatalf("ListActivePasskeys after revoke = %#v, err = %v", afterRevoke, err)
	}
}

func TestAuthLinkSingleConsumeAndExpiration(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	hasSetup, err := st.HasActiveSetupLink(ctx, base)
	if err != nil {
		t.Fatalf("HasActiveSetupLink initial: %v", err)
	}
	if hasSetup {
		t.Fatalf("HasActiveSetupLink initial = true, want false")
	}

	// Non-setup link does not count as an active setup link.
	loginSecret := model.AuthLinkPrefix + "login-1"
	if _, err := st.CreateAuthLink(ctx, model.AuthLinkInput{
		Actor:     "owner",
		Secret:    loginSecret,
		Kind:      model.AuthLinkLogin,
		CreatedBy: "owner",
		Now:       base,
		ExpiresAt: base.Add(15 * time.Minute),
	}); err != nil {
		t.Fatalf("CreateAuthLink login: %v", err)
	}
	hasSetup, err = st.HasActiveSetupLink(ctx, base)
	if err != nil || hasSetup {
		t.Fatalf("HasActiveSetupLink with only login link = (%v, %v), want (false, nil)", hasSetup, err)
	}

	// Active setup link is detected until consumed or expired.
	setupSecret := model.AuthLinkPrefix + "setup-1"
	setupExp := base.Add(24 * time.Hour)
	setupLink, err := st.CreateAuthLink(ctx, model.AuthLinkInput{
		Actor:     "owner",
		Secret:    setupSecret,
		Kind:      model.AuthLinkSetup,
		CreatedBy: "system",
		Now:       base,
		ExpiresAt: setupExp,
	})
	if err != nil {
		t.Fatalf("CreateAuthLink setup: %v", err)
	}
	if setupLink.ID <= 0 || setupLink.Kind != model.AuthLinkSetup || setupLink.UsedAt != nil {
		t.Fatalf("setupLink = %+v", setupLink)
	}
	hasSetup, err = st.HasActiveSetupLink(ctx, base)
	if err != nil || !hasSetup {
		t.Fatalf("HasActiveSetupLink active = (%v, %v), want (true, nil)", hasSetup, err)
	}
	hasSetupAtExp, err := st.HasActiveSetupLink(ctx, setupExp)
	if err != nil || hasSetupAtExp {
		t.Fatalf("HasActiveSetupLink at expiry = (%v, %v), want (false, nil)", hasSetupAtExp, err)
	}

	// Concurrent ConsumeAuthLink succeeds for exactly one caller.
	const callers = 8
	start := make(chan struct{})
	type consumeRes struct {
		link *model.AuthLink
		err  error
	}
	results := make(chan consumeRes, callers)
	consumeAt := base.Add(time.Minute)
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			l, err := st.ConsumeAuthLink(ctx, setupSecret, consumeAt)
			results <- consumeRes{link: l, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	succeeded := 0
	notFound := 0
	for res := range results {
		switch {
		case res.err == nil:
			succeeded++
			if res.link == nil || res.link.ID != setupLink.ID || res.link.UsedAt == nil || !res.link.UsedAt.Time().Equal(consumeAt) {
				t.Errorf("consumed link = %+v, want id=%d used_at=%v", res.link, setupLink.ID, consumeAt)
			}
		case errors.Is(res.err, ErrNotFound):
			notFound++
		default:
			t.Errorf("unexpected ConsumeAuthLink error: %v", res.err)
		}
	}
	if succeeded != 1 || notFound != callers-1 {
		t.Fatalf("concurrent ConsumeAuthLink: succeeded=%d, notFound=%d, want 1 and %d", succeeded, notFound, callers-1)
	}

	// Setup link is no longer active after consumption.
	hasSetup, err = st.HasActiveSetupLink(ctx, consumeAt)
	if err != nil || hasSetup {
		t.Fatalf("HasActiveSetupLink after consume = (%v, %v), want (false, nil)", hasSetup, err)
	}

	// Expired link cannot be consumed.
	expiredSecret := model.AuthLinkPrefix + "invite-expired"
	expAt := base.Add(5 * time.Minute)
	if _, err := st.CreateAuthLink(ctx, model.AuthLinkInput{
		Actor:     "owner",
		Secret:    expiredSecret,
		Kind:      model.AuthLinkInvite,
		CreatedBy: "owner",
		Now:       base,
		ExpiresAt: expAt,
	}); err != nil {
		t.Fatalf("CreateAuthLink expired invite: %v", err)
	}
	if _, err := st.ConsumeAuthLink(ctx, expiredSecret, expAt); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ConsumeAuthLink at expiry err = %v, want ErrNotFound", err)
	}
	if _, err := st.ConsumeAuthLink(ctx, expiredSecret, expAt.Add(time.Second)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ConsumeAuthLink after expiry err = %v, want ErrNotFound", err)
	}
}
