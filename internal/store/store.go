// Package store keeps sibot's state in SQLite: which session belongs to which
// Slack thread, which Slack events were already handled, and what
// `sibot provision` created. Callers see only the app's own types; SQL and the
// driver stay inside this package.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	// Pure Go (no cgo), so the binary cross-compiles and builds without Xcode tools.
	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("store: not found")

// Memory is a Config.Path for tests: a fresh database that lives as long as
// the Store.
const Memory = ":memory:"

type Config struct {
	// Path is the database file, created if missing, or Memory.
	Path string
	// Now defaults to time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

type Store struct {
	db  *sql.DB
	now func() time.Time
	log *slog.Logger
}

// busyTimeout is how long a write waits for another process holding the
// write lock (e.g. `sibot provision` while the bot runs) before failing.
const busyTimeout = 5 * time.Second

func Open(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.Path == "" {
		return nil, errors.New("store: empty path")
	}
	// The path becomes a file: URI, where these would start the query or fragment.
	if strings.ContainsAny(cfg.Path, "?#") {
		return nil, fmt.Errorf("store: path %q contains ? or #", cfg.Path)
	}
	db, err := sql.Open("sqlite", dsn(cfg.Path))
	if err != nil {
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
		return nil, fmt.Errorf("store: %s: %w", cfg.Path, err)
	}

	s := &Store{db: db, now: cfg.Now, log: cfg.Logger}
	if s.now == nil {
		s.now = time.Now
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	return s, nil
}

// dsn sets the pragmas per connection, so they survive database/sql replacing
// a broken connection.
func dsn(path string) string {
	q := url.Values{}
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeout.Milliseconds()))
	// WAL lets readers in other processes (sqlite3 CLI, provision) work while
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
	return s.db.Close()
}

// Timestamps are stored as Unix milliseconds.
func (s *Store) nowMillis() int64 {
	return s.now().UnixMilli()
}

func fromMillis(ms int64) time.Time {
	return time.UnixMilli(ms)
}
