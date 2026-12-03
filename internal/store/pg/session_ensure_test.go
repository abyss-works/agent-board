package pg

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wsk0715/agent-board/internal/model"
)

func TestEnsureSessionCreateAndIdempotentUpsert(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	t1 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	t0 := t1.Add(-5 * time.Minute)

	// 1. Agent session with explicit UserID creates a new session row.
	var id1 int64
	var user1 *string
	err := st.withTx(ctx, func(tx pgx.Tx, _ *[]model.Event) error {
		var err error
		id1, user1, err = EnsureSessionAt(ctx, tx, model.Trace{
			Actor:      "worker",
			SessionID:  "sess-ensure-1",
			ClientHost: "host-a",
			UserID:     "owner",
		}, t1)
		return err
	})
	if err != nil {
		t.Fatalf("first EnsureSessionAt: %v", err)
	}
	if id1 <= 0 || user1 == nil || *user1 != "owner" {
		t.Fatalf("first result = (id=%d, user=%v), want id>0 user=owner", id1, user1)
	}

	// 2. Subsequent call without UserID preserves existing id, first_seen_at, and user_id,
	// while advancing last_seen_at / updated_at and updating last_host.
	var id2 int64
	var user2 *string
	err = st.withTx(ctx, func(tx pgx.Tx, _ *[]model.Event) error {
		var err error
		id2, user2, err = EnsureSessionAt(ctx, tx, model.Trace{
			Actor:      "worker",
			SessionID:  "sess-ensure-1",
			ClientHost: "host-b",
		}, t2)
		return err
	})
	if err != nil {
		t.Fatalf("second EnsureSessionAt: %v", err)
	}
	if id2 != id1 {
		t.Fatalf("id changed on upsert: %d -> %d", id1, id2)
	}
	if user2 == nil || *user2 != "owner" {
		t.Fatalf("user_id not preserved: %v, want owner", user2)
	}

	// 3. Earlier timestamp must not move last_seen_at or updated_at backwards.
	err = st.withTx(ctx, func(tx pgx.Tx, _ *[]model.Event) error {
		id3, _, err := EnsureSessionAt(ctx, tx, model.Trace{
			Actor:      "worker",
			SessionID:  "sess-ensure-1",
			ClientHost: "host-b",
		}, t0)
		if err != nil {
			return err
		}
		if id3 != id1 {
			t.Errorf("third id = %d, want %d", id3, id1)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("third EnsureSessionAt: %v", err)
	}

	var firstSeen, lastSeen, updatedAt time.Time
	var lastHost string
	var storedUser *string
	if err := st.Pool().QueryRow(ctx,
		`SELECT first_seen_at, last_seen_at, last_host, user_id, updated_at
		 FROM session WHERE id = $1`, id1,
	).Scan(&firstSeen, &lastSeen, &lastHost, &storedUser, &updatedAt); err != nil {
		t.Fatalf("query session: %v", err)
	}
	if !firstSeen.Equal(t1) || !lastSeen.Equal(t2) || !updatedAt.Equal(t2) || lastHost != "host-b" || storedUser == nil || *storedUser != "owner" {
		t.Fatalf("stored row = (first=%v last=%v updated=%v host=%q user=%v)", firstSeen, lastSeen, updatedAt, lastHost, storedUser)
	}
}

func TestEnsureSessionUserResolutionAndHostFallback(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	// Agent without UserID -> user_id is NULL, empty host -> "unknown".
	var agentPK int64
	var agentUser *string
	err := st.withTx(ctx, func(tx pgx.Tx, _ *[]model.Event) error {
		var err error
		agentPK, agentUser, err = EnsureSession(ctx, tx, model.Trace{
			Actor:      "worker",
			SessionID:  "sess-agent-null",
			ClientHost: "",
		})
		return err
	})
	if err != nil {
		t.Fatalf("agent EnsureSession: %v", err)
	}
	if agentPK <= 0 || agentUser != nil {
		t.Fatalf("agent result = (id=%d, user=%v), want id>0 user=nil", agentPK, agentUser)
	}
	var lastHost string
	if err := st.Pool().QueryRow(ctx, `SELECT last_host FROM session WHERE id = $1`, agentPK).Scan(&lastHost); err != nil {
		t.Fatalf("query last_host: %v", err)
	}
	if lastHost != "unknown" {
		t.Fatalf("last_host = %q, want unknown", lastHost)
	}

	// Later call with UserID populates previously NULL user_id.
	err = st.withTx(ctx, func(tx pgx.Tx, _ *[]model.Event) error {
		pk, uid, err := EnsureSession(ctx, tx, model.Trace{
			Actor:      "worker",
			SessionID:  "sess-agent-null",
			ClientHost: "laptop",
			UserID:     "owner",
		})
		if err != nil {
			return err
		}
		if pk != agentPK || uid == nil || *uid != "owner" {
			t.Errorf("populated result = (id=%d, user=%v), want (%d, owner)", pk, uid, agentPK)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("populate user_id: %v", err)
	}

	// User-kind actor without explicit UserID resolves user_id = tr.Actor.
	fixedClock := time.Date(2026, 12, 3, 12, 30, 0, 0, time.UTC)
	st.SetClock(func() time.Time { return fixedClock })
	var ownerPK int64
	var ownerUser *string
	err = st.withTx(ctx, func(tx pgx.Tx, _ *[]model.Event) error {
		var err error
		ownerPK, ownerUser, err = st.EnsureSessionTx(ctx, tx, Trace{
			Actor:      "owner",
			SessionID:  "sess-owner-1",
			ClientHost: "workstation",
		})
		return err
	})
	if err != nil {
		t.Fatalf("owner EnsureSessionTx: %v", err)
	}
	if ownerPK <= 0 || ownerUser == nil || *ownerUser != "owner" {
		t.Fatalf("owner result = (id=%d, user=%v), want id>0 user=owner", ownerPK, ownerUser)
	}
	var seenAt time.Time
	if err := st.Pool().QueryRow(ctx, `SELECT first_seen_at FROM session WHERE id = $1`, ownerPK).Scan(&seenAt); err != nil {
		t.Fatalf("query owner first_seen_at: %v", err)
	}
	if !seenAt.Equal(fixedClock) {
		t.Fatalf("owner first_seen_at = %v, want %v", seenAt, fixedClock)
	}
}

func TestEnsureSessionValidationErrors(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx := context.Background()

	if _, _, err := EnsureSession(ctx, nil, model.Trace{Actor: "owner", SessionID: "s1"}); err == nil {
		t.Fatal("nil tx succeeded, want error")
	}

	for name, tr := range map[string]model.Trace{
		"empty actor":   {Actor: "", SessionID: "s1", ClientHost: "desk"},
		"empty session": {Actor: "owner", SessionID: "", ClientHost: "desk"},
		"whitespace":    {Actor: "   ", SessionID: "   ", ClientHost: "desk"},
	} {
		err := st.withTx(ctx, func(tx pgx.Tx, _ *[]model.Event) error {
			_, _, err := EnsureSession(ctx, tx, tr)
			return err
		})
		var ve *model.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%s: err = %v, want *model.ValidationError", name, err)
		}
	}
}

func TestEnsureSessionConcurrentSafety(t *testing.T) {
	st, _ := openCleanStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const workers = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	ids := make([]int64, workers)
	errs := make([]error, workers)

	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			// Use raw transactions without the store's advisory lock so PG's own
			// ON CONFLICT DO UPDATE atomicity is exercised under true concurrency.
			tx, err := st.Pool().Begin(ctx)
			if err != nil {
				errs[idx] = err
				return
			}
			defer func() { _ = tx.Rollback(ctx) }()

			uid := ""
			if idx%2 == 0 {
				uid = "owner"
			}
			pk, _, err := EnsureSession(ctx, tx, model.Trace{
				Actor:      "worker",
				SessionID:  "sess-race-1",
				ClientHost: "desk",
				UserID:     uid,
			})
			if err != nil {
				errs[idx] = err
				return
			}
			if err := tx.Commit(ctx); err != nil {
				errs[idx] = err
				return
			}
			ids[idx] = pk
		}(i)
	}
	close(start)
	wg.Wait()

	var wantID int64
	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d err: %v", i, errs[i])
		}
		if ids[i] <= 0 {
			t.Fatalf("worker %d id = %d, want > 0", i, ids[i])
		}
		if wantID == 0 {
			wantID = ids[i]
		} else if ids[i] != wantID {
			t.Fatalf("worker %d id = %d, want %d", i, ids[i], wantID)
		}
	}

	var storedUser *string
	if err := st.Pool().QueryRow(ctx, `SELECT user_id FROM session WHERE id = $1`, wantID).Scan(&storedUser); err != nil {
		t.Fatalf("query final user_id: %v", err)
	}
	if storedUser == nil || *storedUser != "owner" {
		t.Fatalf("final user_id = %v, want owner", storedUser)
	}
}
