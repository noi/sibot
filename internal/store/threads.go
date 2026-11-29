package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/noi/sibot/internal/client/agent"
)

// ErrThreadActive is returned by CreateThread when the thread already has a
// session that isn't archived.
var ErrThreadActive = errors.New("store: thread already has an active session")

// ThreadKey names a thread by its root message, as chat.Inbound.RootTS gives
// it. It is unique within a bot: two bots can be mentioned in one thread, and
// each holds its own session there.
type ThreadKey struct {
	TeamID    string
	ChannelID string
	RootTS    string
}

func (k ThreadKey) String() string {
	return k.TeamID + "/" + k.ChannelID + "/" + k.RootTS
}

// BotStore is the part of the store one bot reads and writes: its threads and
// the Slack events it has seen.
type BotStore struct {
	s  *Store
	id string
}

// Bot scopes the store to the bot with this ID.
func (s *Store) Bot(id string) *BotStore {
	return &BotStore{s: s, id: id}
}

func (b *BotStore) name(key ThreadKey) string {
	return b.id + ":" + key.String()
}

type Thread struct {
	Key          ThreadKey
	SessionID    agent.SessionID
	CreatedAt    time.Time
	LastActiveAt time.Time
	// ArchivedAt is zero while the session is active.
	ArchivedAt time.Time
	// SeenTS is the newest message in the thread that the session has been
	// sent, empty before the first turn.
	SeenTS string
	// StartedBy is the user whose message started the session.
	StartedBy string
	// Turns counts the session's finished turns.
	Turns int
}

func (t Thread) Archived() bool {
	return !t.ArchivedAt.IsZero()
}

// CreateThread maps the thread to a new session. A thread whose session was
// archived gets the new one in its place; a thread with an active session is
// left alone and ErrThreadActive returned, so two racing mentions can't both
// attach a session and leak one.
func (b *BotStore) CreateThread(ctx context.Context, key ThreadKey, id agent.SessionID, startedBy string) (Thread, error) {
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
		return Thread{}, fmt.Errorf("store: create thread %s: %w", b.name(key), err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Thread{}, fmt.Errorf("store: create thread %s: %w", b.name(key), err)
	}
	if n == 0 {
		return Thread{}, fmt.Errorf("store: create thread %s: %w", b.name(key), ErrThreadActive)
	}
	return Thread{Key: key, SessionID: id, StartedBy: startedBy, CreatedAt: fromMillis(now), LastActiveAt: fromMillis(now)}, nil
}

// GetThread returns archived threads too; check Thread.Archived.
func (b *BotStore) GetThread(ctx context.Context, key ThreadKey) (Thread, error) {
	row := b.s.db.QueryRowContext(ctx, `
SELECT team_id, channel_id, root_ts, session_id, started_by, turns, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE bot_id = ? AND team_id = ? AND channel_id = ? AND root_ts = ?`,
		b.id, key.TeamID, key.ChannelID, key.RootTS)
	t, err := scanThread(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Thread{}, fmt.Errorf("store: get thread %s: %w", b.name(key), ErrNotFound)
	}
	if err != nil {
		return Thread{}, fmt.Errorf("store: get thread %s: %w", b.name(key), err)
	}
	return t, nil
}

// TouchThread records activity now, which postpones the idle archive.
func (b *BotStore) TouchThread(ctx context.Context, key ThreadKey) error {
	return b.updateThread(ctx, "touch", key, `UPDATE threads SET last_active_at = ?
WHERE bot_id = ? AND team_id = ? AND channel_id = ? AND root_ts = ?`)
}

// FinishTurn records a finished turn now, which also postpones the idle
// archive.
func (b *BotStore) FinishTurn(ctx context.Context, key ThreadKey) error {
	return b.updateThread(ctx, "finish turn in", key, `UPDATE threads SET last_active_at = ?, turns = turns + 1
WHERE bot_id = ? AND team_id = ? AND channel_id = ? AND root_ts = ?`)
}

// MarkThreadSeen records ts as the newest message the session has been sent.
func (b *BotStore) MarkThreadSeen(ctx context.Context, key ThreadKey, ts string) error {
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
		return fmt.Errorf("store: mark thread %s seen: %w", b.name(key), ErrNotFound)
	}
	return nil
}

// MarkThreadArchived records that the bot archived the thread's session. It
// is a no-op on a thread already marked, keeping the first time.
func (b *BotStore) MarkThreadArchived(ctx context.Context, key ThreadKey) error {
	return b.updateThread(ctx, "mark archived", key, `UPDATE threads SET archived_at = COALESCE(archived_at, ?)
WHERE bot_id = ? AND team_id = ? AND channel_id = ? AND root_ts = ?`)
}

func (b *BotStore) updateThread(ctx context.Context, op string, key ThreadKey, query string) error {
	res, err := b.s.db.ExecContext(ctx, query, b.s.nowMillis(), b.id, key.TeamID, key.ChannelID, key.RootTS)
	if err != nil {
		return fmt.Errorf("store: %s thread %s: %w", op, b.name(key), err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: %s thread %s: %w", op, b.name(key), err)
	}
	if n == 0 {
		return fmt.Errorf("store: %s thread %s: %w", op, b.name(key), ErrNotFound)
	}
	return nil
}

// ListIdleThreads returns the active threads with no activity for at least
// idle (the bot's thread_idle_archive), least recently active first.
func (b *BotStore) ListIdleThreads(ctx context.Context, idle time.Duration) ([]Thread, error) {
	cutoff := b.s.now().Add(-idle).UnixMilli()
	return b.listThreads(ctx, "list idle threads", `
SELECT team_id, channel_id, root_ts, session_id, started_by, turns, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE bot_id = ? AND archived_at IS NULL AND last_active_at <= ?
ORDER BY last_active_at`, b.id, cutoff)
}

// ListActiveThreads returns the bot's threads whose session isn't archived.
func (b *BotStore) ListActiveThreads(ctx context.Context) ([]Thread, error) {
	return b.listThreads(ctx, "list active threads", `
SELECT team_id, channel_id, root_ts, session_id, started_by, turns, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE bot_id = ? AND archived_at IS NULL ORDER BY last_active_at`, b.id)
}

func (b *BotStore) listThreads(ctx context.Context, op, query string, args ...any) ([]Thread, error) {
	rows, err := b.s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: %s: %w", op, err)
	}
	defer func() { _ = rows.Close() }()
	var out []Thread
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

func scanThread(r scanner) (Thread, error) {
	var (
		t               Thread
		session         string
		created, active int64
		archived        sql.NullInt64
	)
	if err := r.Scan(&t.Key.TeamID, &t.Key.ChannelID, &t.Key.RootTS, &session, &t.StartedBy, &t.Turns, &created, &active, &archived, &t.SeenTS); err != nil {
		return Thread{}, err
	}
	t.SessionID = agent.SessionID(session)
	t.CreatedAt, t.LastActiveAt = fromMillis(created), fromMillis(active)
	if archived.Valid {
		t.ArchivedAt = fromMillis(archived.Int64)
	}
	return t, nil
}

// BotThread is a thread together with the bot it belongs to.
type BotThread struct {
	BotID string
	Thread
}

// ListThreads returns the newest threads first, at most limit of them, of
// the bot with botID or of every bot when it is empty.
func (s *Store) ListThreads(ctx context.Context, botID string, limit int) ([]BotThread, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT bot_id, team_id, channel_id, root_ts, session_id, started_by, turns, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE ? = '' OR bot_id = ? ORDER BY last_active_at DESC LIMIT ?`, botID, botID, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list threads: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []BotThread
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
func (s *Store) FindThread(ctx context.Context, id agent.SessionID) (BotThread, error) {
	t, err := scanBotThread(s.db.QueryRowContext(ctx, `
SELECT bot_id, team_id, channel_id, root_ts, session_id, started_by, turns, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE session_id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return BotThread{}, fmt.Errorf("store: find thread of session %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return BotThread{}, fmt.Errorf("store: find thread of session %s: %w", id, err)
	}
	return t, nil
}

func scanBotThread(r scanner) (BotThread, error) {
	var botID string
	t, err := scanThread(prefixScanner{r, &botID})
	return BotThread{BotID: botID, Thread: t}, err
}

// prefixScanner reads the first column into first and the rest as r would.
type prefixScanner struct {
	r     scanner
	first *string
}

func (p prefixScanner) Scan(dest ...any) error {
	return p.r.Scan(append([]any{p.first}, dest...)...)
}
