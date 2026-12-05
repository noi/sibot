package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/store"
)

// botStore is one bot's part of the Store.
type botStore struct {
	s  *Store
	id string
}

func (s *Store) Bot(id string) store.BotStore {
	return &botStore{s: s, id: id}
}

func (b *botStore) name(key store.ThreadKey) string {
	return b.id + ":" + key.String()
}

// CreateThread maps the thread to a new session. A thread whose session was
// archived gets the new one in its place; a thread with an active session is
// left alone and store.ErrThreadActive returned, so two racing mentions can't both
// attach a session and leak one.
func (b *botStore) CreateThread(ctx context.Context, key store.ThreadKey, id agent.SessionID, startedBy string) (store.Thread, error) {
	now := b.s.nowMillis()
	res, err := b.s.db.ExecContext(ctx, `
INSERT INTO threads (bot_id, team_id, channel_id, root_ts, session_id, started_by, created_at, last_active_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (bot_id, team_id, channel_id, root_ts) DO UPDATE SET
	session_id = excluded.session_id,
	started_by = excluded.started_by,
	turns = 0,
	created_at = excluded.created_at,
	last_active_at = excluded.last_active_at,
	archived_at = NULL,
	seen_ts = ''
WHERE archived_at IS NOT NULL`,
		b.id, key.TeamID, key.ChannelID, key.RootTS, string(id), startedBy, now, now)
	if err != nil {
		return store.Thread{}, fmt.Errorf("store: create thread %s: %w", b.name(key), err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return store.Thread{}, fmt.Errorf("store: create thread %s: %w", b.name(key), err)
	}
	if n == 0 {
		return store.Thread{}, fmt.Errorf("store: create thread %s: %w", b.name(key), store.ErrThreadActive)
	}
	return store.Thread{Key: key, SessionID: id, StartedBy: startedBy, CreatedAt: fromMillis(now), LastActiveAt: fromMillis(now)}, nil
}

// GetThread returns archived threads too; check Thread.Archived.
func (b *botStore) GetThread(ctx context.Context, key store.ThreadKey) (store.Thread, error) {
	row := b.s.db.QueryRowContext(ctx, `
SELECT team_id, channel_id, root_ts, session_id, started_by, turns, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE bot_id = ? AND team_id = ? AND channel_id = ? AND root_ts = ?`,
		b.id, key.TeamID, key.ChannelID, key.RootTS)
	t, err := scanThread(row)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Thread{}, fmt.Errorf("store: get thread %s: %w", b.name(key), store.ErrNotFound)
	}
	if err != nil {
		return store.Thread{}, fmt.Errorf("store: get thread %s: %w", b.name(key), err)
	}
	return t, nil
}

// TouchThread records activity now, which postpones the idle archive.
func (b *botStore) TouchThread(ctx context.Context, key store.ThreadKey) error {
	return b.updateThread(ctx, "touch", key, `UPDATE threads SET last_active_at = ?
WHERE bot_id = ? AND team_id = ? AND channel_id = ? AND root_ts = ?`)
}

// FinishTurn records a finished turn now, which also postpones the idle
// archive.
func (b *botStore) FinishTurn(ctx context.Context, key store.ThreadKey) error {
	return b.updateThread(ctx, "finish turn in", key, `UPDATE threads SET last_active_at = ?, turns = turns + 1
WHERE bot_id = ? AND team_id = ? AND channel_id = ? AND root_ts = ?`)
}

// MarkThreadSeen records ts as the newest message the session has been sent.
func (b *botStore) MarkThreadSeen(ctx context.Context, key store.ThreadKey, ts string) error {
	res, err := b.s.db.ExecContext(ctx, `UPDATE threads SET seen_ts = ?
WHERE bot_id = ? AND team_id = ? AND channel_id = ? AND root_ts = ?`, ts, b.id, key.TeamID, key.ChannelID, key.RootTS)
	if err != nil {
		return fmt.Errorf("store: mark thread %s seen: %w", b.name(key), err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: mark thread %s seen: %w", b.name(key), err)
	}
	if n == 0 {
		return fmt.Errorf("store: mark thread %s seen: %w", b.name(key), store.ErrNotFound)
	}
	return nil
}

// MarkThreadArchived records that the bot archived the thread's session. It
// is a no-op on a thread already marked, keeping the first time.
func (b *botStore) MarkThreadArchived(ctx context.Context, key store.ThreadKey) error {
	return b.updateThread(ctx, "mark archived", key, `UPDATE threads SET archived_at = COALESCE(archived_at, ?)
WHERE bot_id = ? AND team_id = ? AND channel_id = ? AND root_ts = ?`)
}

func (b *botStore) updateThread(ctx context.Context, op string, key store.ThreadKey, query string) error {
	res, err := b.s.db.ExecContext(ctx, query, b.s.nowMillis(), b.id, key.TeamID, key.ChannelID, key.RootTS)
	if err != nil {
		return fmt.Errorf("store: %s thread %s: %w", op, b.name(key), err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: %s thread %s: %w", op, b.name(key), err)
	}
	if n == 0 {
		return fmt.Errorf("store: %s thread %s: %w", op, b.name(key), store.ErrNotFound)
	}
	return nil
}

// ListIdleThreads returns the active threads with no activity for at least
// idle (the bot's thread_idle_archive), least recently active first.
func (b *botStore) ListIdleThreads(ctx context.Context, idle time.Duration) ([]store.Thread, error) {
	cutoff := b.s.now().Add(-idle).UnixMilli()
	return b.listThreads(ctx, "list idle threads", `
SELECT team_id, channel_id, root_ts, session_id, started_by, turns, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE bot_id = ? AND archived_at IS NULL AND last_active_at <= ?
ORDER BY last_active_at`, b.id, cutoff)
}

// ListActiveThreads returns the bot's threads whose session isn't archived.
func (b *botStore) ListActiveThreads(ctx context.Context) ([]store.Thread, error) {
	return b.listThreads(ctx, "list active threads", `
SELECT team_id, channel_id, root_ts, session_id, started_by, turns, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE bot_id = ? AND archived_at IS NULL ORDER BY last_active_at`, b.id)
}

func (b *botStore) listThreads(ctx context.Context, op, query string, args ...any) ([]store.Thread, error) {
	rows, err := b.s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: %s: %w", op, err)
	}
	defer func() { _ = rows.Close() }()
	var out []store.Thread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("store: %s: %w", op, err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: %s: %w", op, err)
	}
	return out, nil
}

type scanner interface{ Scan(dest ...any) error }

func scanThread(r scanner) (store.Thread, error) {
	var (
		t               store.Thread
		session         string
		created, active int64
		archived        sql.NullInt64
	)
	if err := r.Scan(&t.Key.TeamID, &t.Key.ChannelID, &t.Key.RootTS, &session, &t.StartedBy, &t.Turns, &created, &active, &archived, &t.SeenTS); err != nil {
		return store.Thread{}, err
	}
	t.SessionID = agent.SessionID(session)
	t.CreatedAt, t.LastActiveAt = fromMillis(created), fromMillis(active)
	if archived.Valid {
		t.ArchivedAt = fromMillis(archived.Int64)
	}
	return t, nil
}

// ListThreads returns the newest threads first, at most limit of them, of
// the bot with botID or of every bot when it is empty.
func (s *Store) ListThreads(ctx context.Context, botID string, limit int) ([]store.BotThread, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT bot_id, team_id, channel_id, root_ts, session_id, started_by, turns, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE ? = '' OR bot_id = ? ORDER BY last_active_at DESC LIMIT ?`, botID, botID, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list threads: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []store.BotThread
	for rows.Next() {
		t, err := scanBotThread(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list threads: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list threads: %w", err)
	}
	return out, nil
}

// FindThread returns the thread that holds the session.
func (s *Store) FindThread(ctx context.Context, id agent.SessionID) (store.BotThread, error) {
	t, err := scanBotThread(s.db.QueryRowContext(ctx, `
SELECT bot_id, team_id, channel_id, root_ts, session_id, started_by, turns, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE session_id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return store.BotThread{}, fmt.Errorf("store: find thread of session %s: %w", id, store.ErrNotFound)
	}
	if err != nil {
		return store.BotThread{}, fmt.Errorf("store: find thread of session %s: %w", id, err)
	}
	return t, nil
}

func scanBotThread(r scanner) (store.BotThread, error) {
	var botID string
	t, err := scanThread(prefixScanner{r, &botID})
	return store.BotThread{BotID: botID, Thread: t}, err
}

// prefixScanner reads the first column into first and the rest as r would.
type prefixScanner struct {
	r     scanner
	first *string
}

func (p prefixScanner) Scan(dest ...any) error {
	return p.r.Scan(append([]any{p.first}, dest...)...)
}
