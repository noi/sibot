// Package fleet runs every enabled bot in the database in one process, each
// with its own Slack connection, and starts, stops and reconfigures them
// while the others keep running.
//
// The fleet takes its orders from the store alone: it watches it
// (store.WatchChanges) and brings the running bots in line with what is
// saved, so the admin UI can run in another process. It writes each bot's
// status back for the admin UI to show.
package fleet

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/noi/sibot/internal/bot"
	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/chat"
	"github.com/noi/sibot/internal/store"
)

// Store is the part of store.Store the fleet uses.
type Store interface {
	ListBots(ctx context.Context) ([]store.Bot, error)
	GetBot(ctx context.Context, id string) (store.Bot, error)
	GetSlackTokens(ctx context.Context, botID string) (store.SlackTokens, error)
	ListChannels(ctx context.Context, botID string) ([]store.Channel, error)
	ListUsers(ctx context.Context, botID string) ([]store.User, error)
	GetSettings(ctx context.Context) (store.Settings, error)
	GetSlackApp(ctx context.Context, botID string) (store.SlackApp, error)
	SaveBotStatus(ctx context.Context, botID string, st store.BotStatus) error
	WatchChanges(ctx context.Context) <-chan struct{}
	Bot(id string) store.BotStore
}

var _ Store = store.Store(nil)

// Sessions says what a bot's new sessions are created with: its agent
// (version), environment and memory store.
type Sessions func(ctx context.Context, botID string) (bot.SessionSpec, error)

const (
	DefaultMinBackoff = time.Second
	DefaultMaxBackoff = 5 * time.Minute
	// A bot that ran this long before failing starts over from MinBackoff.
	stableAfter = time.Minute
)

type Config struct {
	Store    Store
	Agent    agent.Client
	NewChat  func(store.SlackTokens) (chat.Client, error)
	Sessions Sessions
	// Repos mounts a bot's GitHub repositories; nil, or a nil result,
	// mounts none.
	Repos func(botID string) bot.Repos
	// GCP keeps a bot's Google Cloud token fresh; nil gives none.
	GCP    func(botID string) bot.GCP
	Logger *slog.Logger
	// A bot whose connection fails is restarted after a delay that doubles
	// from MinBackoff up to MaxBackoff.
	MinBackoff, MaxBackoff time.Duration
	// Bot adjusts each bot's Config before it is created (tests shorten
	// its intervals).
	Bot func(*bot.Config)
	// Resync is how often the fleet re-reads the store even without a
	// change notification (DefaultResync when zero).
	Resync time.Duration
	// StatusRefresh is how often every status is saved again, so a reader
	// can tell a fleet that stopped reporting (DefaultStatusRefresh when
	// zero).
	StatusRefresh time.Duration
}

const (
	DefaultResync        = 30 * time.Second
	DefaultStatusRefresh = 30 * time.Second
	// StatusStale is how old a saved status may be before a reader takes
	// it that no fleet runs the bot.
	StatusStale = 3 * DefaultStatusRefresh
)

type State = store.RunState

const (
	Stopped  = store.Stopped
	Starting = store.Starting
	Running  = store.Running
	Failed   = store.Failed
)

type Status struct {
	State State
	// Message says why a bot Failed.
	Message string
	Since   time.Time
}

var ErrNotRunning = errors.New("fleet: not running")

type Fleet struct {
	cfg Config
	log *slog.Logger

	mu      sync.Mutex
	ctx     context.Context // set by Run; nil until then and after
	runners map[string]*runner
	status  map[string]Status
	// dirty are the bots whose status changed since it was last saved.
	dirty   map[string]bool
	written chan struct{}
	// stopping counts the Stops and restarts reconcile left running.
	stopping sync.WaitGroup
}

type runner struct {
	cancel context.CancelFunc
	done   chan struct{}
	// bot is the bot.Bot currently running, nil between attempts.
	bot *bot.Bot
	// tokens is when the Slack tokens it started with were saved; newer
	// ones restart it.
	tokens time.Time
}

func New(cfg Config) (*Fleet, error) {
	if cfg.Store == nil || cfg.Agent == nil || cfg.NewChat == nil || cfg.Sessions == nil {
		return nil, errors.New("fleet: Store, Agent, NewChat and Sessions are required")
	}
	if cfg.MinBackoff <= 0 {
		cfg.MinBackoff = DefaultMinBackoff
	}
	if cfg.MaxBackoff < cfg.MinBackoff {
		cfg.MaxBackoff = max(DefaultMaxBackoff, cfg.MinBackoff)
	}
	if cfg.Resync <= 0 {
		cfg.Resync = DefaultResync
	}
	if cfg.StatusRefresh <= 0 {
		cfg.StatusRefresh = DefaultStatusRefresh
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Fleet{cfg: cfg, log: log, runners: map[string]*runner{}, status: map[string]Status{}, dirty: map[string]bool{}, written: make(chan struct{}, 1)}, nil
}

// Run starts every enabled bot and keeps the running bots in line with the
// store until ctx is done, then stops them all and waits for their turns in
// progress to wrap up.
func (f *Fleet) Run(ctx context.Context) error {
	if _, err := f.cfg.Store.ListBots(ctx); err != nil {
		return fmt.Errorf("fleet: %w", err)
	}
	f.mu.Lock()
	if f.ctx != nil {
		f.mu.Unlock()
		return errors.New("fleet: already running")
	}
	f.ctx = ctx
	f.mu.Unlock()

	statusCtx, stopStatus := context.WithCancel(context.WithoutCancel(ctx))
	statusDone := make(chan struct{})
	go func() {
		defer close(statusDone)
		f.saveStatusLoop(statusCtx)
	}()

	changes := f.cfg.Store.WatchChanges(ctx)
	resync := time.NewTicker(f.cfg.Resync)
	defer resync.Stop()
	for {
		f.reconcile(ctx)
		select {
		case <-ctx.Done():
		case <-changes:
			continue
		case <-resync.C:
			continue
		}
		break
	}

	f.mu.Lock()
	f.ctx = nil
	runners := f.runners
	f.runners = map[string]*runner{}
	f.mu.Unlock()
	for _, r := range runners {
		r.cancel()
	}
	for _, r := range runners {
		<-r.done
	}
	f.stopping.Wait()
	f.mu.Lock()
	for id := range runners {
		f.setStatusLocked(id, Stopped, "")
	}
	f.mu.Unlock()
	stopStatus()
	<-statusDone
	return nil
}

// reconcile starts the enabled bots that aren't running, stops the ones no
// longer enabled (or deleted), restarts those whose Slack tokens were saved
// again, and reloads the rest. A store error leaves everything as it is
// until the next try.
func (f *Fleet) reconcile(ctx context.Context) {
	bots, err := f.cfg.Store.ListBots(ctx)
	if err != nil {
		if ctx.Err() == nil {
			f.log.ErrorContext(ctx, "fleet: list bots", "err", err)
		}
		return
	}
	enabled := map[string]bool{}
	for _, b := range bots {
		if b.Enabled {
			enabled[b.ID] = true
		}
	}
	f.mu.Lock()
	var gone []string
	for id := range f.runners {
		if !enabled[id] {
			gone = append(gone, id)
		}
	}
	f.mu.Unlock()
	for _, id := range gone {
		f.stopping.Go(func() { f.Stop(id) })
	}
	for _, b := range bots {
		if !b.Enabled {
			continue
		}
		tokens, err := f.tokensSaved(ctx, b.ID)
		if err != nil {
			f.log.ErrorContext(ctx, "fleet: read Slack app", "bot", b.ID, "err", err)
			continue
		}
		f.mu.Lock()
		if f.ctx == nil {
			f.mu.Unlock()
			return
		}
		r := f.runners[b.ID]
		switch {
		case r == nil:
			f.startLocked(b.ID, tokens)
		case !r.tokens.Equal(tokens):
			f.mu.Unlock()
			f.stopping.Go(func() {
				if err := f.restart(b.ID, tokens); err != nil && !errors.Is(err, ErrNotRunning) {
					f.log.ErrorContext(ctx, "fleet: restart bot", "bot", b.ID, "err", err)
				}
			})
			continue
		}
		f.mu.Unlock()
		if err := f.Reload(ctx, b.ID); err != nil {
			f.log.ErrorContext(ctx, "fleet: reload bot", "bot", b.ID, "err", err)
		}
	}
}

// tokensSaved is when the bot's Slack tokens were saved; zero without any.
func (f *Fleet) tokensSaved(ctx context.Context, id string) (time.Time, error) {
	app, err := f.cfg.Store.GetSlackApp(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return time.Time{}, nil
	}
	return app.UpdatedAt, err
}

// saveStatusLoop saves the statuses that changed as they change, and all of
// them every StatusRefresh, until ctx is done; then it saves what changed
// last.
func (f *Fleet) saveStatusLoop(ctx context.Context) {
	t := time.NewTicker(f.cfg.StatusRefresh)
	defer t.Stop()
	for {
		all := false
		select {
		case <-ctx.Done():
			sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			f.saveStatus(sctx, false)
			cancel()
			return
		case <-f.written:
		case <-t.C:
			all = true
		}
		f.saveStatus(ctx, all)
	}
}

func (f *Fleet) saveStatus(ctx context.Context, all bool) {
	f.mu.Lock()
	save := map[string]Status{}
	for id, st := range f.status {
		if all || f.dirty[id] {
			save[id] = st
		}
	}
	f.dirty = map[string]bool{}
	f.mu.Unlock()
	for id, st := range save {
		err := f.cfg.Store.SaveBotStatus(ctx, id, store.BotStatus{State: st.State, Message: st.Message, Since: st.Since})
		if err != nil {
			f.log.WarnContext(ctx, "fleet: save status", "bot", id, "err", err)
			f.mu.Lock()
			f.dirty[id] = true
			f.mu.Unlock()
		}
	}
}

// Start starts the bot, or restarts it if it is running, reading its tokens
// and settings afresh. Use it after the tokens change; Reload is enough for
// anything else.
func (f *Fleet) Start(id string) error {
	tokens, err := f.tokensSaved(context.Background(), id)
	if err != nil {
		return err
	}
	return f.restart(id, tokens)
}

func (f *Fleet) restart(id string, tokens time.Time) error {
	f.Stop(id)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ctx == nil {
		return ErrNotRunning
	}
	if _, ok := f.runners[id]; !ok { // a concurrent Start got here first
		f.startLocked(id, tokens)
	}
	return nil
}

func (f *Fleet) startLocked(id string, tokens time.Time) {
	ctx, cancel := context.WithCancel(f.ctx)
	r := &runner{cancel: cancel, done: make(chan struct{}), tokens: tokens}
	f.runners[id] = r
	f.setStatusLocked(id, Starting, "")
	go func() {
		defer close(r.done)
		f.loop(ctx, id, r)
	}()
}

// Stop stops the bot and waits for its turns in progress to wrap up. It is a
// no-op for a bot that isn't running.
func (f *Fleet) Stop(id string) {
	f.mu.Lock()
	r := f.runners[id]
	delete(f.runners, id)
	f.mu.Unlock()
	if r == nil {
		return
	}
	r.cancel()
	<-r.done
	f.mu.Lock()
	f.setStatusLocked(id, Stopped, "")
	f.mu.Unlock()
}

// Reload applies the bot's channels, users, idle archive and session settings
// to it while it runs, without reconnecting. It is a no-op for a bot that
// isn't running; one between attempts picks them up when it starts again.
func (f *Fleet) Reload(ctx context.Context, id string) error {
	f.mu.Lock()
	r := f.runners[id]
	var b *bot.Bot
	if r != nil {
		b = r.bot
	}
	f.mu.Unlock()
	if b == nil {
		return nil
	}
	set, err := f.settings(ctx, id)
	if err != nil {
		return err
	}
	return b.Reconfigure(set)
}

// Status is Stopped for a bot the fleet never started.
func (f *Fleet) Status(id string) Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.status[id]; ok {
		return s
	}
	return Status{State: Stopped}
}

func (f *Fleet) setStatusLocked(id string, s State, msg string) {
	if cur, ok := f.status[id]; ok && cur.State == s && cur.Message == msg {
		return
	}
	f.status[id] = Status{State: s, Message: msg, Since: time.Now()}
	f.dirty[id] = true
	select {
	case f.written <- struct{}{}:
	default:
	}
}

func (f *Fleet) setStatus(id string, s State, msg string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setStatusLocked(id, s, msg)
}

// loop runs the bot until ctx is done, restarting it with backoff when its
// connection fails.
func (f *Fleet) loop(ctx context.Context, id string, r *runner) {
	log := f.log.With("bot", id)
	backoff := f.cfg.MinBackoff
	for {
		started := time.Now()
		err := f.runOnce(ctx, id, r)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("the Slack connection closed")
		}
		if time.Since(started) >= stableAfter {
			backoff = f.cfg.MinBackoff
		}
		log.ErrorContext(ctx, "fleet: bot stopped, restarting", "err", err, "in", backoff)
		f.setStatus(id, Failed, err.Error())
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, f.cfg.MaxBackoff)
	}
}

func (f *Fleet) runOnce(ctx context.Context, id string, r *runner) error {
	tok, err := f.cfg.Store.GetSlackTokens(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return errors.New("no Slack tokens saved")
	} else if err != nil {
		return err
	}
	ch, err := f.cfg.NewChat(tok)
	if err != nil {
		return err
	}
	set, err := f.settings(ctx, id)
	if err != nil {
		return err
	}
	cfg := bot.Config{
		Agent:        f.cfg.Agent,
		Chat:         ch,
		Store:        f.cfg.Store.Bot(id),
		Channels:     set.Channels,
		AllChannels:  set.AllChannels,
		AllowedUsers: set.AllowedUsers,
		AllUsers:     set.AllUsers,
		IdleArchive:  set.IdleArchive,
		Logger:       f.log.With("bot", id),
	}
	if f.cfg.Repos != nil {
		cfg.Repos = f.cfg.Repos(id)
	}
	if f.cfg.GCP != nil {
		cfg.GCP = f.cfg.GCP(id)
	}
	if f.cfg.Bot != nil {
		f.cfg.Bot(&cfg)
	}
	b, err := bot.New(cfg)
	if err != nil {
		return err
	}
	f.mu.Lock()
	r.bot = b
	f.setStatusLocked(id, Running, "")
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		r.bot = nil
		f.mu.Unlock()
	}()
	if len(set.Channels) == 0 && set.AllChannels == nil {
		f.log.WarnContext(ctx, "fleet: bot has no channels, so it will answer no one", "bot", id)
	}
	if len(set.AllowedUsers) == 0 && !set.AllUsers {
		f.log.WarnContext(ctx, "fleet: bot has no users, so it will answer no one", "bot", id)
	}
	return b.Run(ctx)
}

func (f *Fleet) settings(ctx context.Context, id string) (bot.Settings, error) {
	st := f.cfg.Store
	b, err := st.GetBot(ctx, id)
	if err != nil {
		return bot.Settings{}, err
	}
	global, err := st.GetSettings(ctx)
	if err != nil {
		return bot.Settings{}, err
	}
	chs, err := st.ListChannels(ctx, id)
	if err != nil {
		return bot.Settings{}, err
	}
	users, err := st.ListUsers(ctx, id)
	if err != nil {
		return bot.Settings{}, err
	}
	set := bot.Settings{IdleArchive: global.ThreadIdleArchive, Channels: map[string]bot.Channel{}, AllUsers: b.UserScope == store.ScopeAll}
	if b.ThreadIdleArchive > 0 {
		set.IdleArchive = b.ThreadIdleArchive
	}
	all := b.ChannelScope == store.ScopeAll
	if all || len(chs) > 0 {
		spec, err := f.cfg.Sessions(ctx, id)
		if err != nil {
			return bot.Settings{}, fmt.Errorf("session settings: %w", err)
		}
		if all {
			set.AllChannels = &spec
		} else {
			for _, c := range chs {
				set.Channels[c.ID] = bot.Channel{Session: spec}
			}
		}
	}
	if !set.AllUsers {
		for _, u := range users {
			set.AllowedUsers = append(set.AllowedUsers, u.ID)
		}
	}
	return set, nil
}
