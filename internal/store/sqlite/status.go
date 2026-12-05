package sqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/noi/sibot/internal/store"
)

func (s *Store) SaveBotStatus(ctx context.Context, botID string, st store.BotStatus) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO bot_status (bot_id, state, message, since, reported_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (bot_id) DO UPDATE SET
	state = excluded.state, message = excluded.message, since = excluded.since, reported_at = excluded.reported_at`,
		botID, string(st.State), st.Message, st.Since.UnixMilli(), s.nowMillis())
	if err != nil {
		return fmt.Errorf("store: save status of bot %s: %w", botID, err)
	}
	return nil
}

func (s *Store) ListBotStatus(ctx context.Context) (map[string]store.BotStatus, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT bot_id, state, message, since, reported_at FROM bot_status`)
	if err != nil {
		return nil, fmt.Errorf("store: list bot status: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]store.BotStatus{}
	for rows.Next() {
		var (
			id, state, msg  string
			since, reported int64
		)
		if err := rows.Scan(&id, &state, &msg, &since, &reported); err != nil {
			return nil, fmt.Errorf("store: list bot status: %w", err)
		}
		out[id] = store.BotStatus{State: store.RunState(state), Message: msg, Since: fromMillis(since), ReportedAt: fromMillis(reported)}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list bot status: %w", err)
	}
	return out, nil
}

// DefaultWatchInterval is how often WatchChanges reads the change counter.
const DefaultWatchInterval = time.Second

// WatchChanges polls changes.version, which triggers bump on every write to
// what running bots depend on, from any connection or process.
func (s *Store) WatchChanges(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	go func() {
		defer close(ch)
		t := time.NewTicker(s.watchInterval)
		defer t.Stop()
		last, err := s.changeVersion(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			v, verr := s.changeVersion(ctx)
			if verr != nil {
				if ctx.Err() == nil {
					s.log.WarnContext(ctx, "store: watch changes", "err", verr)
				}
				continue
			}
			if err == nil && v == last {
				continue
			}
			last, err = v, nil
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}()
	return ch
}

func (s *Store) changeVersion(ctx context.Context) (int64, error) {
	var v int64
	err := s.db.QueryRowContext(ctx, `SELECT version FROM changes`).Scan(&v)
	return v, err
}
