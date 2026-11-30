package pg

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wsk0715/agent-board/internal/model"
)

func TestEventCursorFollowsCommitVisibility(t *testing.T) {
	firstStore, dsn := openCleanStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	secondStore, err := Open(ctx, dsn, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secondStore.Close() })

	firstInserted := make(chan struct{})
	releaseFirst := make(chan struct{})
	firstDone := make(chan error, 1)
	secondDone := make(chan error, 1)
	appendEvent := func(tx pgx.Tx, events *[]model.Event, subject string) error {
		return emitEventTx(ctx, tx, events, time.Now(), nil, nil, model.EventSessionCreated, subject, trOwner.Actor, trOwner.SessionID, nil)
	}
	go func() {
		firstDone <- firstStore.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
			if err := appendEvent(tx, events, "first"); err != nil {
				return err
			}
			close(firstInserted)
			select {
			case <-releaseFirst:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-firstInserted:
	case err := <-firstDone:
		t.Fatalf("first writer stopped before inserting its event: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	go func() {
		secondDone <- secondStore.withTx(ctx, func(tx pgx.Tx, events *[]model.Event) error {
			return appendEvent(tx, events, "second")
		})
	}()

	// Wait for positive evidence that the second writer either reached the
	// database lock or committed. Avoid assuming the goroutine has run after a sleep.
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		var waiting bool
		err := firstStore.Pool().QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
		)`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-secondDone:
			t.Fatalf("second writer completed while an earlier event was uncommitted: %v", err)
		case <-poll.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	items, cursor, err := firstStore.ListEvents(ctx, EventFilter{Limit: 1})
	if err != nil || len(items) != 0 || cursor != 0 {
		t.Fatalf("events while first commit is held = %v, cursor = %d, err = %v", items, cursor, err)
	}
	close(releaseFirst)
	for _, done := range []<-chan error{firstDone, secondDone} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	for _, subject := range []string{"first", "second"} {
		items, next, err := firstStore.ListEvents(ctx, EventFilter{After: cursor, Limit: 1})
		if err != nil || len(items) != 1 || items[0].Subject != subject || next <= cursor {
			t.Fatalf("event after %d = %v, cursor = %d, err = %v, want %q", cursor, items, next, err, subject)
		}
		cursor = next
	}
}
