// Package bot answers Slack threads: a mention in an allowed channel starts
// a Managed Agents session for that Slack thread, and later mentions in the
// thread continue it. Messages without a mention are never answered; the
// ones posted since the session's last turn go to the agent as context with
// the next mention, along with the messages the mention links to, when its
// poster may read them. The reply is posted at once and edited as the agent writes.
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
	"sync/atomic"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/store"
)

// Store is the part of store.BotStore the bot uses.
type Store interface {
	MarkEventSeen(ctx context.Context, eventID string) (bool, error)
	CreateThread(ctx context.Context, key store.ThreadKey, id agent.SessionID, startedBy string) (store.Thread, error)
	GetThread(ctx context.Context, key store.ThreadKey) (store.Thread, error)
	TouchThread(ctx context.Context, key store.ThreadKey) error
	FinishTurn(ctx context.Context, key store.ThreadKey) error
	MarkThreadArchived(ctx context.Context, key store.ThreadKey) error
	MarkThreadSeen(ctx context.Context, key store.ThreadKey, ts string) error
	ListIdleThreads(ctx context.Context, idle time.Duration) ([]store.Thread, error)
	PruneEvents(ctx context.Context) (int64, error)
}

var _ Store = store.BotStore(nil)

type Channel struct {
	// Session is what new sessions in the channel are created with.
	Session SessionSpec
}

// Repos mounts a bot's GitHub repositories in its sessions and keeps their
// tokens fresh.
type Repos interface {
	// SessionResources are the repositories for a new session, with fresh
	// tokens.
	SessionResources(ctx context.Context) ([]agent.RepoResource, error)
	// Refresh renews the running session's repository tokens.
	Refresh(ctx context.Context, id agent.SessionID) error
}

type SessionSpec struct {
	Agent              agent.AgentRef
	EnvironmentID      string
	MemoryStoreID      string // empty for none
	MemoryAccess       agent.MemoryAccess
	MemoryInstructions string
	// VaultIDs are the vaults whose credentials the session may use.
	VaultIDs []string
}

// GCP keeps a bot's Google Cloud token fresh: it can't be renewed during a
// turn, since a credential change reaches a session only at its next turn.
type GCP interface {
	// BeforeTurn puts a fresh token in the bot's credential, when it has
	// one. A failure is reported elsewhere; the turn goes on without.
	BeforeTurn(ctx context.Context)
	// RevokedSince reports whether the bot's access was narrowed after t,
	// which stops the turns running then.
	RevokedSince(ctx context.Context, t time.Time) bool
}

const (
	DefaultSweepInterval  = 10 * time.Minute
	DefaultUpdateInterval = 1200 * time.Millisecond
)

type Config struct {
	Agent agent.Client
	Chat  chat.Client
	Store Store

	// Channels and AllChannels are where the bot answers, AllowedUsers and
	// AllUsers whom; see Settings.
	Channels     map[string]Channel
	AllChannels  *SessionSpec
	AllowedUsers []string
	AllUsers     bool
	// Repos is nil for a bot without repositories.
	Repos Repos
	// GCP is nil for a bot that can't be given Google Cloud access.
	GCP GCP
	// RepoRefresh is how often a running turn renews its repository
	// tokens. Defaults to 45 minutes.
	RepoRefresh time.Duration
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
	agent       agent.Client
	chat        chat.Client
	store       Store
	settings    atomic.Pointer[settings]
	repos       Repos
	gcp         GCP
	repoRefresh time.Duration
	sweepInt    time.Duration
	limiter     *limiter
	log         *slog.Logger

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
	b := &Bot{
		agent:       cfg.Agent,
		chat:        cfg.Chat,
		store:       cfg.Store,
		repos:       cfg.Repos,
		gcp:         cfg.GCP,
		repoRefresh: cfg.RepoRefresh,
		sweepInt:    cfg.SweepInterval,
		limiter:     &limiter{interval: cfg.UpdateInterval},
		log:         cfg.Logger,
		threads:     map[store.ThreadKey]*threadQueue{},
	}
	if err := b.Reconfigure(Settings{
		Channels: cfg.Channels, AllChannels: cfg.AllChannels,
		AllowedUsers: cfg.AllowedUsers, AllUsers: cfg.AllUsers,
		IdleArchive: cfg.IdleArchive,
	}); err != nil {
		return nil, err
	}
	if b.sweepInt <= 0 {
		b.sweepInt = DefaultSweepInterval
	}
	if b.repoRefresh <= 0 {
		b.repoRefresh = repoTokenRefresh
	}
	if b.limiter.interval <= 0 {
		b.limiter.interval = DefaultUpdateInterval
	}
	if b.log == nil {
		b.log = slog.Default()
	}
	return b, nil
}

// Settings are the parts of Config that can change while the bot runs.
type Settings struct {
	// Channels are the channels the bot answers in, by channel ID.
	Channels map[string]Channel
	// AllChannels, when set, also makes the bot answer in every other
	// channel Slack delivers its mentions from (the ones it is a member
	// of), with these sessions.
	AllChannels *SessionSpec
	// AllowedUsers are the users the bot answers, unless AllUsers is set.
	// Empty without AllUsers answers no one.
	AllowedUsers []string
	AllUsers     bool
	IdleArchive  time.Duration
}

type settings struct {
	channels    map[string]Channel
	allChannels *SessionSpec
	users       map[string]bool
	allUsers    bool
	idle        time.Duration
}

// channel says how the bot answers in the channel, if it does.
func (s *settings) channel(id string) (Channel, bool) {
	if ch, ok := s.channels[id]; ok {
		return ch, true
	}
	if s.allChannels != nil {
		return Channel{Session: *s.allChannels}, true
	}
	return Channel{}, false
}

func (s *settings) answers(userID string) bool {
	return s.allUsers || s.users[userID]
}

func checkSpec(s SessionSpec) error {
	if s.Agent.ID == "" || s.EnvironmentID == "" {
		return errors.New("session agent and environment are required")
	}
	return nil
}

// Reconfigure replaces the bot's settings without dropping its connection.
// Messages from then on are checked against the new ones; a turn already
// running finishes with the session it has.
func (b *Bot) Reconfigure(s Settings) error {
	if s.IdleArchive <= 0 {
		return errors.New("bot: IdleArchive must be positive")
	}
	channels := make(map[string]Channel, len(s.Channels))
	for id, ch := range s.Channels {
		if err := checkSpec(ch.Session); err != nil {
			return fmt.Errorf("bot: channel %s: %w", id, err)
		}
		channels[id] = ch
	}
	var all *SessionSpec
	if s.AllChannels != nil {
		if err := checkSpec(*s.AllChannels); err != nil {
			return fmt.Errorf("bot: all channels: %w", err)
		}
		spec := *s.AllChannels
		all = &spec
	}
	users := make(map[string]bool, len(s.AllowedUsers))
	for _, u := range s.AllowedUsers {
		users[u] = true
	}
	b.settings.Store(&settings{channels: channels, allChannels: all, users: users, allUsers: s.AllUsers, idle: s.IdleArchive})
	return nil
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
	set := b.settings.Load()
	if _, ok := set.channel(m.ChannelID); !ok {
		log.InfoContext(ctx, "bot: ignoring message in a channel that isn't one of the bot's")
		return false
	}
	if !set.answers(m.UserID) {
		log.InfoContext(ctx, "bot: ignoring message from a user the bot doesn't answer")
		return false
	}
	return true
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
