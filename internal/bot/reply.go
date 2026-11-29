package bot

import (
	"context"
	"sync"
	"time"

	"github.com/noi/sibot/internal/client/chat"
)

// reply is a posted message that is edited as the turn streams. Edits run in
// their own goroutine and only the newest content is sent, so a slow or
// rate-limited chat.update never holds up reading the agent's stream, and
// deltas that pile up meanwhile go out as one edit.
type reply struct {
	chat    chat.Client
	ref     chat.MessageRef
	limiter *limiter
	log     func(err error)

	mu      sync.Mutex
	latest  chat.Content
	sent    chat.Content
	pending bool

	wake chan struct{}
	stop chan struct{}
	done chan struct{}
}

func (b *Bot) newReply(ctx context.Context, ref chat.MessageRef) *reply {
	r := &reply{
		chat:    b.chat,
		ref:     ref,
		limiter: b.limiter,
		log: func(err error) {
			b.log.WarnContext(ctx, "bot: edit reply", "channel", ref.ChannelID, "ts", ref.TS, "err", err)
		},
		wake: make(chan struct{}, 1),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go r.loop(ctx)
	return r
}

func (r *reply) set(c chat.Content) {
	r.mu.Lock()
	r.latest, r.pending = c, true
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *reply) loop(ctx context.Context) {
	defer close(r.done)
	for {
		select {
		case <-r.stop:
			return
		case <-r.wake:
		}
		if !r.limiter.wait(ctx, r.stop) {
			return
		}
		r.mu.Lock()
		c, ok := r.latest, r.pending && r.latest != r.sent
		r.pending = false
		r.mu.Unlock()
		if !ok {
			continue
		}
		// In-progress edits are best effort: the final one carries the answer.
		if err := r.chat.Update(ctx, r.ref, c); err != nil {
			r.log(err)
			continue
		}
		r.mu.Lock()
		r.sent = c
		r.mu.Unlock()
	}
}

// finish stops the in-progress edits and makes the final one, which doesn't
// wait for the limiter.
func (r *reply) finish(ctx context.Context, c chat.Content) error {
	close(r.stop)
	<-r.done
	return r.chat.Update(ctx, r.ref, c)
}

// limiter spaces calls at least interval apart. Slots are handed out in
// order, so concurrent replies take turns.
type limiter struct {
	interval time.Duration

	mu   sync.Mutex
	next time.Time
}

// wait reports false when ctx or stop ended the wait first.
func (l *limiter) wait(ctx context.Context, stop <-chan struct{}) bool {
	l.mu.Lock()
	now := time.Now()
	at := l.next
	if at.Before(now) {
		at = now
	}
	l.next = at.Add(l.interval)
	l.mu.Unlock()

	t := time.NewTimer(time.Until(at))
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	case <-stop:
		return false
	}
}
