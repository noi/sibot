package store

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// EventRetention is how long MarkEventSeen remembers an event_id; PruneEvents
// forgets older ones.
//
// Slack retries an event that wasn't acked within 3 seconds up to 3 times:
// nearly immediately, after 1 minute and after 5 minutes. Apps that opt in to
// Delayed Events also get hourly retries for 24 hours after that
// (https://docs.slack.dev/apis/events-api/, "Retries" and "Delayed events
// retry"). The Socket Mode docs give no schedule of their own; its payloads
// are the Events API ones. 48 hours covers even Delayed Events with margin,
// and an event_id row is a few dozen bytes.
const EventRetention = 48 * time.Hour

// MarkEventSeen reports whether this is the first time eventID was seen, and
// records it. Concurrent calls with the same ID get true exactly once.
func (b *BotStore) MarkEventSeen(ctx context.Context, eventID string) (bool, error) {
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

// PruneEvents forgets event IDs first seen more than EventRetention ago and
// returns how many.
func (b *BotStore) PruneEvents(ctx context.Context) (int64, error) {
	cutoff := b.s.now().Add(-EventRetention).UnixMilli()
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
