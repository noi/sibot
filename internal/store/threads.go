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

// ThreadKey names a thread by its root message, as chat.Inbound.RootTS gives it.
type ThreadKey struct {
	TeamID    string
	ChannelID string
	RootTS    string
}

func (k ThreadKey) String() string {
	return k.TeamID + "/" + k.ChannelID + "/" + k.RootTS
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
}

func (t Thread) Archived() bool {
	return !t.ArchivedAt.IsZero()
}

// CreateThread maps the thread to a new session. A thread whose session was
// archived gets the new one in its place; a thread with an active session is
// left alone and ErrThreadActive returned, so two racing mentions can't both
// attach a session and leak one.
func (s *Store) CreateThread(ctx context.Context, key ThreadKey, id agent.SessionID) (Thread, error) {
	now := s.nowMillis()
	res, err := s.db.ExecContext(ctx, `
INSERT INTO threads (team_id, channel_id, root_ts, session_id, created_at, last_active_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (team_id, channel_id, root_ts) DO UPDATE SET
	session_id = excluded.session_id,
	created_at = excluded.created_at,
	last_active_at = excluded.last_active_at,
	archived_at = NULL,
	seen_ts = ''
WHERE archived_at IS NOT NULL`,
		key.TeamID, key.ChannelID, key.RootTS, string(id), now, now)
	if err != nil {
		return Thread{}, fmt.Errorf("store: create thread %s: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Thread{}, fmt.Errorf("store: create thread %s: %w", key, err)
	}
	if n == 0 {
		return Thread{}, fmt.Errorf("store: create thread %s: %w", key, ErrThreadActive)
	}
	return Thread{Key: key, SessionID: id, CreatedAt: fromMillis(now), LastActiveAt: fromMillis(now)}, nil
}

// GetThread returns archived threads too; check Thread.Archived.
func (s *Store) GetThread(ctx context.Context, key ThreadKey) (Thread, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT team_id, channel_id, root_ts, session_id, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE team_id = ? AND channel_id = ? AND root_ts = ?`,
		key.TeamID, key.ChannelID, key.RootTS)
	t, err := scanThread(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Thread{}, fmt.Errorf("store: get thread %s: %w", key, ErrNotFound)
	}
	if err != nil {
		return Thread{}, fmt.Errorf("store: get thread %s: %w", key, err)
	}
	return t, nil
}

// TouchThread records activity now, which postpones the idle archive.
func (s *Store) TouchThread(ctx context.Context, key ThreadKey) error {
	return s.updateThread(ctx, "touch", key, `UPDATE threads SET last_active_at = ?
WHERE team_id = ? AND channel_id = ? AND root_ts = ?`)
}

// MarkThreadSeen records ts as the newest message the session has been sent.
func (s *Store) MarkThreadSeen(ctx context.Context, key ThreadKey, ts string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE threads SET seen_ts = ?
WHERE team_id = ? AND channel_id = ? AND root_ts = ?`, ts, key.TeamID, key.ChannelID, key.RootTS)
	if err != nil {
		return fmt.Errorf("store: mark thread %s seen: %w", key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: mark thread %s seen: %w", key, err)
	}
	if n == 0 {
		return fmt.Errorf("store: mark thread %s seen: %w", key, ErrNotFound)
	}
	return nil
}

// MarkThreadArchived records that the bot archived the thread's session. It
// is a no-op on a thread already marked, keeping the first time.
func (s *Store) MarkThreadArchived(ctx context.Context, key ThreadKey) error {
	return s.updateThread(ctx, "mark archived", key, `UPDATE threads SET archived_at = COALESCE(archived_at, ?)
WHERE team_id = ? AND channel_id = ? AND root_ts = ?`)
}

func (s *Store) updateThread(ctx context.Context, op string, key ThreadKey, query string) error {
	res, err := s.db.ExecContext(ctx, query, s.nowMillis(), key.TeamID, key.ChannelID, key.RootTS)
	if err != nil {
		return fmt.Errorf("store: %s thread %s: %w", op, key, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: %s thread %s: %w", op, key, err)
	}
	if n == 0 {
		return fmt.Errorf("store: %s thread %s: %w", op, key, ErrNotFound)
	}
	return nil
}

// ListIdleThreads returns the active threads with no activity for at least
// idle (config.yaml's thread_idle_archive), least recently active first.
func (s *Store) ListIdleThreads(ctx context.Context, idle time.Duration) ([]Thread, error) {
	cutoff := s.now().Add(-idle).UnixMilli()
	rows, err := s.db.QueryContext(ctx, `
SELECT team_id, channel_id, root_ts, session_id, created_at, last_active_at, archived_at, seen_ts
FROM threads WHERE archived_at IS NULL AND last_active_at <= ?
ORDER BY last_active_at`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("store: list idle threads: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Thread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list idle threads: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list idle threads: %w", err)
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
	if err := r.Scan(&t.Key.TeamID, &t.Key.ChannelID, &t.Key.RootTS, &session, &created, &active, &archived, &t.SeenTS); err != nil {
		return Thread{}, err
	}
	t.SessionID = agent.SessionID(session)
	t.CreatedAt, t.LastActiveAt = fromMillis(created), fromMillis(active)
	if archived.Valid {
		t.ArchivedAt = fromMillis(archived.Int64)
	}
	return t, nil
}
