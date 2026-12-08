// Package store persists projects, issues and activity in a single SQLite
// file. It owns every transactional business rule: key issuance, cycle
// checks, version bumps and the activity record written with each change.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/wsk0715/agent-board/internal/model"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// SchemaVersion is the user_version the store expects after migrating.
const SchemaVersion = 27

// goSteps are the migrations that need more than SQL. The step of version n
// runs after the SQL file of that version, in the same transaction.
var goSteps = map[int]func(ctx context.Context, tx *sql.Tx) error{
	14: backfillDocumentState,
}

// Sentinel errors returned by the store. HTTP maps them to status codes.
var (
	ErrNotFound         = errors.New("not found")
	ErrDuplicateKey     = errors.New("duplicate key")
	ErrProjectNotActive = errors.New("project not active")
	ErrCycle            = errors.New("cycle")
	ErrVersionMismatch  = errors.New("version mismatch")
)

// RefError reports an issue key referenced by a field that does not exist.
type RefError struct {
	Field string // "parent" or "depends_on[i]"
	Key   string
}

func (e *RefError) Error() string { return fmt.Sprintf("%s: issue %s not found", e.Field, e.Key) }

// Store is the SQLite-backed persistence layer. One Store per database file.
type Store struct {
	db        *sql.DB
	path      string
	writeMu   sync.Mutex
	now       func() time.Time
	pending   []model.Event
	hookMu    sync.RWMutex
	eventHook func([]model.Event)
}

// DSN builds the connection string used for path: WAL, busy timeout,
// foreign keys and immediate write transactions.
func DSN(path string) string {
	return "file:" + filepath.ToSlash(path) +
		"?_pragma=journal_mode(wal)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"
}

// Open opens or creates the database at path and applies pending migrations.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", DSN(path))
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, path: path, now: time.Now}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// FileSize returns the size of the database file in bytes. The write-ahead
// log beside it is not counted.
func (s *Store) FileSize() (int64, error) {
	fi, err := os.Stat(s.path)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the underlying handle for maintenance such as VACUUM INTO.
func (s *Store) DB() *sql.DB { return s.db }

// SetClock replaces the time source. Tests use it for deterministic stamps.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

// SetEventHook registers a callback invoked with committed events in id order
// after each write transaction commits and releases the write lock.
func (s *Store) SetEventHook(fn func([]model.Event)) {
	s.hookMu.Lock()
	s.eventHook = fn
	s.hookMu.Unlock()
}

func (s *Store) stamp() model.Time { return model.NewTime(s.now()) }

func (s *Store) migrate(ctx context.Context) error {
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)

	var current int
	if err := s.db.QueryRowContext(ctx, "pragma user_version").Scan(&current); err != nil {
		return fmt.Errorf("read user_version: %w", err)
	}
	for _, name := range names {
		n, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("migration name %q: %w", name, err)
		}
		if n <= current {
			continue
		}
		body, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("apply %s: %w", name, err)
		}
		if step := goSteps[n]; step != nil {
			if err := step(ctx, tx); err != nil {
				tx.Rollback()
				return fmt.Errorf("apply %s: %w", name, err)
			}
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("pragma user_version = %d", n)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		current = n
	}
	if current != SchemaVersion {
		return fmt.Errorf("schema version %d, expected %d", current, SchemaVersion)
	}
	return nil
}

// EnsureActors inserts or updates the declared actors. Rows for actors no
// longer declared are kept so activity records stay valid.
func (s *Store) EnsureActors(ctx context.Context, actors []model.Actor) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		now := s.stamp().String()
		for _, a := range actors {
			if _, err := tx.ExecContext(ctx,
				`insert into actor(id, kind, created_at) values (?, ?, ?)
				 on conflict(id) do update set kind = excluded.kind`, a.ID, string(a.Kind), now); err != nil {
				return err
			}
		}
		return nil
	})
}

// ListActors returns all persisted actors ordered with user actors first,
// followed by agent actors in creation and ID order.
func (s *Store) ListActors(ctx context.Context) ([]model.Actor, error) {
	rows, err := s.db.QueryContext(ctx, `select id, kind from actor order by case when kind = 'user' then 0 else 1 end, created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []model.Actor{}
	for rows.Next() {
		var a model.Actor
		var kind string
		if err := rows.Scan(&a.ID, &kind); err != nil {
			return nil, err
		}
		a.Kind = model.ActorKind(kind)
		items = append(items, a)
	}
	return items, rows.Err()
}

// EnsureAgentActor registers id as an agent actor if it does not already exist.
// It returns created=true only when a new row is inserted. Existing user actors
// and malformed IDs fail with a *model.ValidationError on "actor".
func (s *Store) EnsureAgentActor(ctx context.Context, id string) (created bool, err error) {
	if !model.ValidActorID(id) {
		return false, &model.ValidationError{Fields: []model.FieldError{
			{Field: "actor", Message: "행위자 ID는 영문 소문자와 숫자 1~32자여야 합니다."},
		}}
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		var kind string
		err := tx.QueryRowContext(ctx, `select kind from actor where id = ?`, id).Scan(&kind)
		switch {
		case err == nil:
			if kind == string(model.ActorUser) {
				return &model.ValidationError{Fields: []model.FieldError{
					{Field: "actor", Message: "user 종류 행위자는 기기 승인 로그인을 쓸 수 없습니다."},
				}}
			}
			created = false
			return nil
		case errors.Is(err, sql.ErrNoRows):
			if _, err := tx.ExecContext(ctx, `insert into actor(id, kind, created_at) values (?, 'agent', ?)`, id, s.stamp().String()); err != nil {
				return err
			}
			created = true
			return nil
		default:
			return err
		}
	})
	if err != nil {
		return false, err
	}
	return created, nil
}

// EnsureActorIfAbsent inserts an actor with the given kind if it does not yet
// exist, without modifying any existing row, and returns the stored actor.
func (s *Store) EnsureActorIfAbsent(ctx context.Context, id string, kind model.ActorKind) (model.Actor, error) {
	if !model.ValidActorID(id) {
		return model.Actor{}, &model.ValidationError{Fields: []model.FieldError{
			{Field: "actor", Message: "행위자 ID는 영문 소문자와 숫자 1~32자여야 합니다."},
		}}
	}
	if _, ok := model.ParseActorKind(string(kind)); !ok {
		return model.Actor{}, &model.ValidationError{Fields: []model.FieldError{
			{Field: "kind", Message: "행위자 종류는 user 또는 agent여야 합니다."},
		}}
	}
	var out model.Actor
	err := s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`insert or ignore into actor(id, kind, created_at) values (?, ?, ?)`,
			id, string(kind), s.stamp().String(),
		); err != nil {
			return err
		}
		var storedKind string
		if err := tx.QueryRowContext(ctx, `select id, kind from actor where id = ?`, id).Scan(&out.ID, &storedKind); err != nil {
			return err
		}
		out.Kind = model.ActorKind(storedKind)
		out.Active = true
		return nil
	})
	if err != nil {
		return model.Actor{}, err
	}
	return out, nil
}

// write runs fn in a serialized write transaction.
func (s *Store) write(ctx context.Context, fn func(tx *sql.Tx) error) error {
	var committed []model.Event
	if err := func() error {
		s.writeMu.Lock()
		defer func() {
			s.pending = nil
			s.writeMu.Unlock()
		}()
		s.pending = nil
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if len(s.pending) > 0 {
			committed = append([]model.Event(nil), s.pending...)
		}
		return nil
	}(); err != nil {
		return err
	}
	if len(committed) > 0 {
		s.hookMu.RLock()
		hook := s.eventHook
		s.hookMu.RUnlock()
		if hook != nil {
			hook(committed)
		}
	}
	return nil
}
