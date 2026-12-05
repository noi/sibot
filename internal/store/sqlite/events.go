package sqlite

import (
	"context"
	"errors"
	"fmt"

	"github.com/noi/sibot/internal/store"
)

func (b *botStore) MarkEventSeen(ctx context.Context, eventID string) (bool, error) {
	if eventID == "" {
		return false, errors.New("store: mark event seen: empty event ID")
	}
	res, err := b.s.db.ExecContext(ctx, `
INSERT INTO seen_events (bot_id, event_id, seen_at) VALUES (?, ?, ?)
ON CONFLICT (bot_id, event_id) DO NOTHING`, b.id, eventID, b.s.nowMillis())
	if err != nil {
		return false, fmt.Errorf("store: mark event %s seen: %w", eventID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: mark event %s seen: %w", eventID, err)
	}
	return n == 1, nil
}

func (b *botStore) PruneEvents(ctx context.Context) (int64, error) {
	cutoff := b.s.now().Add(-store.EventRetention).UnixMilli()
	res, err := b.s.db.ExecContext(ctx, `DELETE FROM seen_events WHERE bot_id = ? AND seen_at < ?`, b.id, cutoff)
	if err != nil {
		return 0, fmt.Errorf("store: prune events: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: prune events: %w", err)
	}
	return n, nil
}
