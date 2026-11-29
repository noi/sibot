// Package bot is sibot's thread mode: a mention in an allowed channel starts
// a Managed Agents session for that Slack thread, and later mentions in the
// thread continue it. Messages without a mention are never answered; the
// ones posted since the session's last turn go to the agent as context with
// the next mention, along with the messages the mention links to, when its
// poster may read them. In a 1:1 DM no mention is needed: each top-level
// message starts a thread the same way, and every message in it is a turn.
// The reply is posted at once and edited as the agent writes.
//
// It depends only on agent.Client, chat.Client and a small Store interface,
// so its tests run on the in-memory fakes.
package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/store"
)

// Store is the part of *store.Store the bot uses.
type Store interface {
	MarkEventSeen(ctx context.Context, eventID string) (bool, error)
	CreateThread(ctx context.Context, key store.ThreadKey, id agent.SessionID) (store.Thread, error)
	GetThread(ctx context.Context, key store.ThreadKey) (store.Thread, error)
	TouchThread(ctx context.Context, key store.ThreadKey) error
	MarkThreadArchived(ctx context.Context, key store.ThreadKey) error
	MarkThreadSeen(ctx context.Context, key store.ThreadKey, ts string) error
	ListIdleThreads(ctx context.Context, idle time.Duration) ([]store.Thread, error)
	PruneEvents(ctx context.Context) (int64, error)
}

var _ Store = (*store.Store)(nil)

// Mode is how sessions are held in a channel.
type Mode string

// ModeThread gives each thread its own session. It is the only mode so far.
const ModeThread Mode = "thread"

type Channel struct {
	Mode Mode
	// Session is what new sessions in the channel are created with.
	Session SessionSpec
}

type DM struct {
	// Users are the only users whose DMs the bot answers; empty means no
	// one.
	Users []string
	// Session is separate from the channels' so that a memory store given
	// to channel sessions doesn't take in what is said in DMs, or the
	// reverse, unless it is set here too.
	Session SessionSpec
}

type SessionSpec struct {
	Agent         agent.AgentRef
	EnvironmentID string
	MemoryStoreID string // empty for none
}

const (
	DefaultSweepInterval  = 10 * time.Minute
	DefaultUpdateInterval = 1200 * time.Millisecond
)

type Config struct {
	Agent agent.Client
	Chat  chat.Client
	Store Store

	// Channels are the only channels the bot answers in, by channel ID.
	Channels map[string]Channel
	// AllowedUsers, when not empty, are the only users the bot answers in
	// Channels. DMs are allowed by DM.Users alone.
	AllowedUsers []string
	// DM is how the bot answers 1:1 direct messages. The zero value answers
	// none.
	DM DM
	// IdleArchive is how long a thread stays quiet before its session is archived.
	IdleArchive time.Duration
	// SweepInterval is how often idle threads are archived and old event
	// IDs pruned. Defaults to DefaultSweepInterval.
	SweepInterval time.Duration
	// UpdateInterval is the least time between two in-progress edits of
	// replies, across the whole bot. chat.update is a Tier 3 method (about
	// 50 calls a minute per workspace), and the default stays under that
	// however many replies stream at once. The final edit of a reply doesn't
	// wait for it.
	UpdateInterval time.Duration
	Logger         *slog.Logger
}

type Bot struct {
	agent    agent.Client
	chat     chat.Client
	store    Store
	channels map[string]Channel
	users    map[string]bool
	dmUsers  map[string]bool
	dm       Channel
	idle     time.Duration
	sweepInt time.Duration
	limiter  *limiter
	log      *slog.Logger

	mu sync.Mutex
	// threads holds the threads someone is working on: a running turn or
	// an archive in progress. Messages arriving meanwhile wait in it.
	threads map[store.ThreadKey]*threadQueue
}

type threadQueue struct {
	pending []chat.Inbound
}

func New(cfg Config) (*Bot, error) {
	if cfg.Agent == nil || cfg.Chat == nil || cfg.Store == nil {
		return nil, errors.New("bot: Agent, Chat and Store are required")
	}
	if cfg.IdleArchive <= 0 {
		return nil, errors.New("bot: IdleArchive must be positive")
	}
	channels := make(map[string]Channel, len(cfg.Channels))
	for id, ch := range cfg.Channels {
		if ch.Mode != ModeThread {
			return nil, fmt.Errorf("bot: channel %s: unsupported mode %q", id, ch.Mode)
		}
		if ch.Session.Agent.ID == "" || ch.Session.EnvironmentID == "" {
			return nil, fmt.Errorf("bot: channel %s: session agent and environment are required", id)
		}
		channels[id] = ch
	}
	users := make(map[string]bool, len(cfg.AllowedUsers))
	for _, u := range cfg.AllowedUsers {
		users[u] = true
	}
	dmUsers := make(map[string]bool, len(cfg.DM.Users))
	for _, u := range cfg.DM.Users {
		dmUsers[u] = true
	}
	if len(dmUsers) > 0 && (cfg.DM.Session.Agent.ID == "" || cfg.DM.Session.EnvironmentID == "") {
		return nil, errors.New("bot: DM: session agent and environment are required")
	}
	b := &Bot{
		agent:    cfg.Agent,
		chat:     cfg.Chat,
		store:    cfg.Store,
		channels: channels,
		users:    users,
		dmUsers:  dmUsers,
		dm:       Channel{Mode: ModeThread, Session: cfg.DM.Session},
		idle:     cfg.IdleArchive,
		sweepInt: cfg.SweepInterval,
		limiter:  &limiter{interval: cfg.UpdateInterval},
		log:      cfg.Logger,
		threads:  map[store.ThreadKey]*threadQueue{},
	}
	if b.sweepInt <= 0 {
		b.sweepInt = DefaultSweepInterval
	}
	if b.limiter.interval <= 0 {
		b.limiter.interval = DefaultUpdateInterval
	}
	if b.log == nil {
		b.log = slog.Default()
	}
	return b, nil
}

// Run blocks until ctx is done or the chat connection fails. On the way out
// it waits for the turns in progress to wrap up.
func (b *Bot) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	wg.Go(func() { b.sweepLoop(ctx) })
	err := b.chat.Run(ctx, b.handle)
	cancel()
	wg.Wait()
	return err
}

func (b *Bot) handle(ctx context.Context, m chat.Inbound) {
	log := b.log.With("event_id", m.EventID, "channel", m.ChannelID, "thread_ts", m.RootTS(), "user", m.UserID)
	first, err := b.store.MarkEventSeen(ctx, m.EventID)
	if err != nil {
		// Without dedup a redelivery could be answered twice, and every
		// answer costs credits: drop it.
		log.ErrorContext(ctx, "bot: dropping message, can't dedupe it", "err", err)
		return
	}
	if !first {
		log.DebugContext(ctx, "bot: duplicate event")
		return
	}
	if !b.allowed(ctx, log, m) {
		return
	}
	key := store.ThreadKey{TeamID: m.TeamID, ChannelID: m.ChannelID, RootTS: m.RootTS()}
	if !b.enqueue(key, m) {
		log.InfoContext(ctx, "bot: thread busy, message queued for the next turn")
		return
	}
	b.work(ctx, key)
}

func (b *Bot) allowed(ctx context.Context, log *slog.Logger, m chat.Inbound) bool {
	if m.IsDM {
		if !b.dmUsers[m.UserID] {
			log.InfoContext(ctx, "bot: ignoring DM from a user not in dm.allowed_users")
			return false
		}
		return true
	}
	if _, ok := b.channels[m.ChannelID]; !ok {
		log.InfoContext(ctx, "bot: ignoring message in a channel not in allowed_channels")
		return false
	}
	if len(b.users) > 0 && !b.users[m.UserID] {
		log.InfoContext(ctx, "bot: ignoring message from a user not in allowed_users")
		return false
	}
	return true
}

// channel is what the thread's sessions are held by. A DM never uses
// Channels, even if its ID is listed there, so listing one can't turn DMs on.
func (b *Bot) channel(channelID string, dm bool) (Channel, bool) {
	if dm {
		return b.dm, true
	}
	ch, ok := b.channels[channelID]
	return ch, ok
}

// enqueue adds m to the thread's queue and reports whether the caller is now
// the thread's worker and must call work.
func (b *Bot) enqueue(key store.ThreadKey, m chat.Inbound) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if q, busy := b.threads[key]; busy {
		q.pending = append(q.pending, m)
		return false
	}
	b.threads[key] = &threadQueue{pending: []chat.Inbound{m}}
	return true
}

// claim makes the caller the thread's worker if no one is, with nothing
// queued yet. The caller must call work afterwards to release it.
func (b *Bot) claim(key store.ThreadKey) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, busy := b.threads[key]; busy {
		return false
	}
	b.threads[key] = &threadQueue{}
	return true
}

// next takes everything queued for the thread, releasing the thread when
// nothing is.
func (b *Bot) next(key store.ThreadKey) []chat.Inbound {
	b.mu.Lock()
	defer b.mu.Unlock()
	q := b.threads[key]
	msgs := q.pending
	q.pending = nil
	if len(msgs) == 0 {
		delete(b.threads, key)
	}
	// Each message is handled in its own goroutine, so they can queue out
	// of order.
	slices.SortStableFunc(msgs, func(a, b chat.Inbound) int { return chat.CompareTS(a.TS, b.TS) })
	return msgs
}

// work runs turns for the thread until its queue is empty. Messages that
// queued up during a turn go to the agent together as the next turn, so a
// burst of messages costs one turn rather than one each.
func (b *Bot) work(ctx context.Context, key store.ThreadKey) {
	for {
		msgs := b.next(key)
		if len(msgs) == 0 {
			return
		}
		if ctx.Err() != nil {
			b.postStopped(ctx, key, msgs)
			continue
		}
		b.runTurn(ctx, key, msgs)
	}
}

// postStopped tells the thread that queued messages won't be answered.
// Their event IDs are already marked seen, so Slack's redelivery wouldn't
// bring them back either.
func (b *Bot) postStopped(ctx context.Context, key store.ThreadKey, msgs []chat.Inbound) {
	ctx, cancel := detached(ctx)
	defer cancel()
	if _, err := b.chat.Post(ctx, key.ChannelID, key.RootTS, chat.Content{Markdown: msgStoppedQueued}); err != nil {
		b.log.WarnContext(ctx, "bot: post shutdown notice", "thread", key.String(), "messages", len(msgs), "err", err)
	}
}

// detached is for the last writes after ctx is canceled at shutdown, such
// as the final edit of a reply.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}
