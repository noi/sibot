package firestore

import (
	"context"
	"errors"
	"fmt"
	"time"

	fs "cloud.google.com/go/firestore"
	"google.golang.org/grpc/codes"

	"github.com/noi/sibot/internal/store"
)

// eventDoc remembers a Slack event ID. Firestore's TTL policy on ExpireAt
// deletes it some time after it expires (within a day or so, not at once),
// so MarkEventSeen also treats an expired one as gone.
type eventDoc struct {
	BotID    string    `firestore:"botId"`
	SeenAt   time.Time `firestore:"seenAt"`
	ExpireAt time.Time `firestore:"expireAt"`
}

func (b *botStore) eventRef(eventID string) *fs.DocumentRef {
	return b.s.c.Collection(colSeenEvents).Doc(b.id + ":" + eventID)
}

// MarkEventSeen creates the event's document: Create fails for all but one
// of racing callers, without a transaction to contend on. An expired
// document is deleted only if unchanged since read, then created again.
func (b *botStore) MarkEventSeen(ctx context.Context, eventID string) (bool, error) {
	if eventID == "" {
		return false, errors.New("store: mark event seen: empty event ID")
	}
	op := fmt.Sprintf("mark event %s seen", eventID)
	ref := b.eventRef(eventID)
	for {
		now := b.s.nowMs()
		_, err := ref.Create(ctx, eventDoc{BotID: b.id, SeenAt: now, ExpireAt: now.Add(store.EventRetention)})
		if err == nil {
			return true, nil
		}
		if contended(ctx, err) {
			continue
		}
		if !isCode(err, codes.AlreadyExists) {
			return false, wrap(op, err)
		}
		snap, err := ref.Get(ctx)
		if notFound(err) || contended(ctx, err) {
			continue
		}
		if err != nil {
			return false, wrap(op, err)
		}
		var d eventDoc
		if err := snap.DataTo(&d); err != nil {
			return false, wrap(op, err)
		}
		if now.Before(d.ExpireAt) {
			return false, nil
		}
		_, err = ref.Delete(ctx, fs.LastUpdateTime(snap.UpdateTime))
		if err != nil && !isCode(err, codes.FailedPrecondition) && !notFound(err) && !contended(ctx, err) {
			return false, wrap(op, err)
		}
	}
}

// PruneEvents deletes what the TTL policy hasn't yet, so the count matches
// SQLite's.
func (b *botStore) PruneEvents(ctx context.Context) (int64, error) {
	cutoff := b.s.nowMs().Add(-store.EventRetention)
	snaps, err := b.s.c.Collection(colSeenEvents).
		Where("botId", "==", b.id).Where("seenAt", "<", cutoff).
		Documents(ctx).GetAll()
	if err != nil {
		return 0, wrap("prune events", err)
	}
	var n int64
	for _, snap := range snaps {
		if _, err := snap.Ref.Delete(ctx, fs.LastUpdateTime(snap.UpdateTime)); err != nil {
			if isCode(err, codes.FailedPrecondition) || notFound(err) {
				continue
			}
			return n, wrap("prune events", err)
		}
		n++
	}
	return n, nil
}
