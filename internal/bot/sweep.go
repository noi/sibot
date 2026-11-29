package bot

import (
	"context"
	"errors"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/store"
)

func (b *Bot) sweepLoop(ctx context.Context) {
	t := time.NewTicker(b.sweepInt)
	defer t.Stop()
	for {
		b.sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// sweep archives the sessions of idle threads and forgets old event IDs.
// A failure is logged and retried on the next sweep.
func (b *Bot) sweep(ctx context.Context) {
	threads, err := b.store.ListIdleThreads(ctx, b.settings.Load().idle)
	if err != nil {
		b.log.ErrorContext(ctx, "bot: list idle threads", "err", err)
	}
	for _, t := range threads {
		if ctx.Err() != nil {
			return
		}
		// A thread with a turn running is skipped. Claiming it also holds
		// back a message that arrives mid-archive; work then handles it
		// like any message in an archived thread.
		if !b.claim(t.Key) {
			continue
		}
		b.archive(ctx, t)
		b.work(ctx, t.Key)
	}
	if n, err := b.store.PruneEvents(ctx); err != nil {
		b.log.ErrorContext(ctx, "bot: prune events", "err", err)
	} else if n > 0 {
		b.log.DebugContext(ctx, "bot: pruned event IDs", "count", n)
	}
}

func (b *Bot) archive(ctx context.Context, t store.Thread) {
	log := b.log.With("thread", t.Key.String(), "session", t.SessionID)
	if err := b.agent.ArchiveSession(ctx, t.SessionID); err != nil {
		// Archiving twice may fail; what matters is that it is archived now.
		if !errors.Is(err, agent.ErrNotFound) && !b.sessionArchived(ctx, t.SessionID) {
			log.ErrorContext(ctx, "bot: archive idle session", "err", err)
			return
		}
	}
	if err := b.store.MarkThreadArchived(ctx, t.Key); err != nil {
		log.ErrorContext(ctx, "bot: mark thread archived", "err", err)
		return
	}
	log.InfoContext(ctx, "bot: archived idle session")
}

func (b *Bot) sessionArchived(ctx context.Context, id agent.SessionID) bool {
	s, err := b.agent.GetSession(ctx, id)
	if errors.Is(err, agent.ErrNotFound) {
		return true
	}
	return err == nil && s.Status == agent.StatusArchived
}
