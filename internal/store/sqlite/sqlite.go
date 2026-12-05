// Package sqlite keeps sibot's state (store.Store) in a SQLite file, for
// running sibot on one machine and for tests. SQL and the driver stay inside
// this package.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	// Pure Go (no cgo), so the binary cross-compiles and builds without Xcode tools.
	driver "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
)

var _ store.Store = (*Store)(nil)

// Memory is a Config.Path for tests: a fresh database that lives as long as
// the Store.
const Memory = ":memory:"

type Config struct {
	// Path is the database file, created if missing, or Memory.
	Path string
	// Now defaults to time.Now.
	Now    func() time.Time
	Logger *slog.Logger
	// Key seals and opens the secrets kept in the database. Without it the
	// store works, but the methods that need it return store.ErrNoKey.
	Key *secret.Key
	// Exclusive takes the store's lease (AcquireLease) before migrating, so
	// Open fails with store.ErrLocked while another process runs the bots,
	// and never changes the schema under it. AcquireLease then hands out
	// the lease already held.
	Exclusive bool
	// WatchInterval is how often WatchChanges looks for changes
	// (DefaultWatchInterval when zero).
	WatchInterval time.Duration
}

type Store struct {
	db   *sql.DB
	path string
	now  func() time.Time
	log  *slog.Logger
	key  *secret.Key
	// watchInterval is WatchChanges' polling interval.
	watchInterval time.Duration

	// lock is the lease's file lock while this Store holds it, and leased
	// whether AcquireLease has handed it out.
	mu     sync.Mutex
	lock   *os.File
	leased bool
}

// busyTimeout is how long a write waits for another process holding the
// write lock (e.g. the sqlite3 CLI) before failing.
const busyTimeout = 5 * time.Second

func Open(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.Path == "" {
		return nil, errors.New("store: empty path")
	}
	// The path becomes a file: URI, where these would start the query or fragment.
	if strings.ContainsAny(cfg.Path, "?#") {
		return nil, fmt.Errorf("store: path %q contains ? or #", cfg.Path)
	}
	var lock *os.File
	if cfg.Exclusive && cfg.Path != Memory {
		var err error
		if lock, err = lockFile(lockPath(cfg.Path)); err != nil {
			return nil, fmt.Errorf("store: %s: %w", cfg.Path, err)
		}
	}
	db, err := sql.Open("sqlite", dsn(cfg.Path))
	if err != nil {
		closeLock(lock)
		return nil, fmt.Errorf("store: open %s: %w", cfg.Path, err)
	}
	// One connection serializes the process's own reads and writes, so they
	// never see SQLITE_BUSY from each other; the bot's load is a few queries
	// per message. It is also what keeps a Memory database alive: each new
	// connection to :memory: would be a separate, empty database.
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	if err := migrate(ctx, db, migrations); err != nil {
		_ = db.Close()
		closeLock(lock)
		return nil, fmt.Errorf("store: %s: %w", cfg.Path, err)
	}

	s := &Store{db: db, path: cfg.Path, now: cfg.Now, log: cfg.Logger, key: cfg.Key, lock: lock}
	if s.now == nil {
		s.now = time.Now
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	s.watchInterval = cfg.WatchInterval
	if s.watchInterval <= 0 {
		s.watchInterval = DefaultWatchInterval
	}
	return s, nil
}

// dsn sets the pragmas per connection, so they survive database/sql replacing
// a broken connection.
func dsn(path string) string {
	q := url.Values{}
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeout.Milliseconds()))
	// WAL lets readers in other processes (the sqlite3 CLI) work while
	// the bot writes. A Memory database ignores it.
	q.Add("_pragma", "journal_mode(WAL)")
	// In WAL mode NORMAL can lose the last commits on power loss but never
	// corrupts the file; losing a moment of dedup or thread state is acceptable.
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	// BEGIN IMMEDIATE takes the write lock up front, so busy_timeout applies;
	// a deferred transaction that upgrades to a write can fail with
	// SQLITE_BUSY without waiting.
	q.Set("_txlock", "immediate")
	return "file:" + path + "?" + q.Encode()
}

func (s *Store) Close() error {
	err := s.db.Close()
	s.mu.Lock()
	closeLock(s.lock)
	s.lock = nil
	s.mu.Unlock()
	return err
}

func closeLock(f *os.File) {
	if f != nil {
		_ = f.Close()
	}
}

// Timestamps are stored as Unix milliseconds.
func (s *Store) nowMillis() int64 {
	return s.now().UnixMilli()
}

func fromMillis(ms int64) time.Time {
	return time.UnixMilli(ms)
}

// tx runs fn in a transaction. The error names op.
func (s *Store) tx(ctx context.Context, op string, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: %s: %w", op, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return fmt.Errorf("store: %s: %w", op, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: %s: %w", op, err)
	}
	return nil
}

// expectOne turns an update that matched no row into store.ErrNotFound.
func expectOne(res sql.Result, err error, op string) error {
	if err != nil {
		return fmt.Errorf("store: %s: %w", op, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: %s: %w", op, err)
	}
	if n == 0 {
		return fmt.Errorf("store: %s: %w", op, store.ErrNotFound)
	}
	return nil
}

func isUnique(err error) bool {
	var e *driver.Error
	return errors.As(err, &e) && (e.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE || e.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY)
}
