package firestore

import (
	"context"
	"time"

	fs "cloud.google.com/go/firestore"

	"github.com/noi/sibot/internal/store"
)

// botStatus/{botID}: kept apart from bots/, so the runner's reports don't
// wake the listeners on bots/.
const colBotStatus = "botStatus"

type statusDoc struct {
	State      string    `firestore:"state"`
	Message    string    `firestore:"message"`
	Since      time.Time `firestore:"since"`
	ReportedAt time.Time `firestore:"reportedAt"`
}

func (s *Store) SaveBotStatus(ctx context.Context, botID string, st store.BotStatus) error {
	_, err := s.c.Collection(colBotStatus).Doc(botID).Set(ctx, statusDoc{
		State: string(st.State), Message: st.Message, Since: time.UnixMilli(st.Since.UnixMilli()), ReportedAt: s.nowMs(),
	})
	return wrap("save status of bot "+botID, err)
}

func (s *Store) ListBotStatus(ctx context.Context) (map[string]store.BotStatus, error) {
	snaps, err := s.c.Collection(colBotStatus).Documents(ctx).GetAll()
	if err != nil {
		return nil, wrap("list bot status", err)
	}
	out := map[string]store.BotStatus{}
	for _, snap := range snaps {
		var d statusDoc
		if err := snap.DataTo(&d); err != nil {
			return nil, wrap("list bot status", err)
		}
		out[snap.Ref.ID] = store.BotStatus{State: store.RunState(d.State), Message: d.Message, Since: d.Since, ReportedAt: d.ReportedAt}
	}
	return out, nil
}

// WatchChanges listens to the collections running bots read. Each listener
// delivers the current state first, which counts as a (spurious) change.
func (s *Store) WatchChanges(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	notify := func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	queries := []fs.Query{
		s.c.Collection(colBots).Query,
		s.c.Collection(colSlack).Query,
		s.c.Collection(colConfig).Query,
	}
	done := make(chan struct{})
	for _, q := range queries {
		go func() {
			defer func() { done <- struct{}{} }()
			s.listen(ctx, q, notify)
		}()
	}
	go func() {
		for range queries {
			<-done
		}
		close(ch)
	}()
	return ch
}

// listen calls notify on each snapshot of q until ctx is done, listening
// again after an error.
func (s *Store) listen(ctx context.Context, q fs.Query, notify func()) {
	backoff := time.Second
	for ctx.Err() == nil {
		it := q.Snapshots(ctx)
		for {
			if _, err := it.Next(); err != nil {
				if ctx.Err() == nil {
					s.log.WarnContext(ctx, "store: listen for changes", "err", err, "retry_in", backoff)
				}
				break
			}
			backoff = time.Second
			notify()
		}
		it.Stop()
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
			backoff = min(2*backoff, time.Minute)
			notify()
		}
	}
}
