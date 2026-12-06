// Package store defines what sibot keeps: the bots, their sealed Slack
// tokens and the IDs of their Claude resources, which session belongs to
// which Slack thread, which Slack events were already handled, and the
// GitHub App with the repositories each bot mounts.
//
// Store and BotStore are the operations the rest of sibot uses, in its own
// terms. Each backend implements them (sqlite/ for local use and tests) and
// must pass the conformance suite in storetest/; the invariants the suite
// checks are written on the methods below.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/noi/sibot/internal/client/agent"
)

var (
	ErrNotFound = errors.New("store: not found")
	// ErrNameTaken is returned when another bot that isn't deleted already
	// has the name.
	ErrNameTaken = errors.New("store: another bot has this name")
	// ErrSlackAppTaken is returned when another bot that isn't deleted
	// already uses the Slack app.
	ErrSlackAppTaken = errors.New("store: another bot uses this Slack app")
	// ErrNoKey is returned by the methods that seal or open secrets when the
	// Store was opened without a master key.
	ErrNoKey = errors.New("store: no master key to seal or open secrets")
	// ErrThreadActive is returned by CreateThread when the thread already
	// has a session that isn't archived.
	ErrThreadActive = errors.New("store: thread already has an active session")
	// ErrInUse is returned when the GitHub App would be removed or replaced
	// by another while a bot's repositories go through it.
	ErrInUse = errors.New("store: still in use")
	// ErrLocked is returned by AcquireLease while another process holds the
	// lease.
	ErrLocked = errors.New("store: another sibot is running the bots on this database")
)

// Store is everything sibot keeps, across bots.
//
// Every method that names a bot treats a deleted bot as missing
// (ErrNotFound), except where it says otherwise. Timestamps the store sets
// come from its clock, at millisecond precision.
type Store interface {
	// CreateBot adds a bot. b.ID must come from NewBotID; the caller picks
	// it so it can name the bot's Claude resources before the bot is
	// saved. The name must be unique among the bots that aren't deleted
	// (ErrNameTaken). The new bot answers in listed channels (none yet), to
	// every user, with memory access read_write; PromptLanguage defaults to
	// "en". The returned bot has CreatedAt and UpdatedAt set.
	CreateBot(ctx context.Context, b Bot) (Bot, error)
	// GetBot returns ErrNotFound for a deleted bot.
	GetBot(ctx context.Context, id string) (Bot, error)
	// ListBots returns the bots that aren't deleted, oldest first (by
	// CreatedAt, then ID).
	ListBots(ctx context.Context) ([]Bot, error)
	// UpdateBot saves the Name, Description, Enabled and ThreadIdleArchive
	// of b, and nothing else. A name another live bot has fails with
	// ErrNameTaken.
	UpdateBot(ctx context.Context, b Bot) error
	// DeleteBot marks the bot deleted and disabled, and forgets its Slack
	// app and tokens, channels, users, repositories and Google Cloud
	// access. Its threads and agent versions stay, so what it did can still
	// be looked up, and its ID is never reused; its name and Slack app are
	// free for another bot.
	DeleteBot(ctx context.Context, id string) error

	// SaveResources records the bot's Claude resources. An empty ID leaves
	// the one already saved, so they can be saved one at a time as they
	// are made.
	SaveResources(ctx context.Context, botID, agentID, environmentID, memoryStoreID string) error
	// SetPinnedVersion pins the agent version new sessions use; 0 follows
	// the latest. A negative version is an error.
	SetPinnedVersion(ctx context.Context, botID string, version int) error
	// SetPromptLanguage fails on an empty language.
	SetPromptLanguage(ctx context.Context, botID, lang string) error
	// SetMemory fails on an Access other than read_write or read_only.
	SetMemory(ctx context.Context, botID string, m MemorySettings) error
	// RecordAgentVersion upserts the version (by bot and version number):
	// recording one again replaces its summary and fixed part, and keeps
	// its CreatedAt. An empty FixedLanguage is "en".
	RecordAgentVersion(ctx context.Context, botID string, v AgentVersion) error
	// ListAgentVersions returns the versions sibot made for the bot, by
	// version.
	ListAgentVersions(ctx context.Context, botID string) (map[int]AgentVersion, error)

	// SaveSlack replaces the bot's Slack app and tokens, all of them: an
	// empty AppToken or SigningSecret is saved as not set. It needs the bot
	// token and at least one of the other two (CheckSlack). The tokens are
	// sealed with the master key, bound to the bot and the field
	// (TokenAAD), before they leave the process. An app another live bot
	// uses fails with ErrSlackAppTaken: two bots on one app would each get
	// a share of the other's events.
	SaveSlack(ctx context.Context, botID string, app SlackApp, tok SlackTokens) error
	// GetSlackApp returns ErrNotFound until the bot's tokens are saved.
	GetSlackApp(ctx context.Context, botID string) (SlackApp, error)
	// GetSlackTokens opens the bot's sealed tokens. A value sealed for
	// another bot or field fails to open (secret.ErrCorrupt).
	GetSlackTokens(ctx context.Context, botID string) (SlackTokens, error)

	// SetChannels sets where the bot answers, replacing the list as a
	// whole: on error (an empty or repeated ID, an unknown scope) nothing
	// changes. The list is kept under ScopeAll too, so switching back to
	// ScopeListed brings it back.
	SetChannels(ctx context.Context, botID string, scope Scope, chs []Channel) error
	// ListChannels returns the bot's channels by ID.
	ListChannels(ctx context.Context, botID string) ([]Channel, error)
	// SetUsers sets whom the bot answers, as SetChannels does where.
	SetUsers(ctx context.Context, botID string, scope Scope, users []User) error
	// ListUsers returns the bot's users by ID.
	ListUsers(ctx context.Context, botID string) ([]User, error)

	// GetSettings returns the defaults for what was never saved.
	GetSettings(ctx context.Context) (Settings, error)
	// SaveSettings refuses an idle archive under MinThreadIdleArchive and
	// an empty model.
	SaveSettings(ctx context.Context, set Settings) error

	// ListThreads returns the newest threads first (by LastActiveAt), at
	// most limit of them, of the bot with botID or of every bot when it is
	// empty. Deleted bots' threads are included.
	ListThreads(ctx context.Context, botID string, limit int) ([]BotThread, error)
	// FindThread returns the thread that holds the session.
	FindThread(ctx context.Context, id agent.SessionID) (BotThread, error)
	// Bot scopes the store to one bot's threads and events. It doesn't
	// check that the bot exists.
	Bot(id string) BotStore

	// SaveGitHubApp registers sibot's one GitHub App, or replaces its slug
	// and key; the key is sealed (AppKeyAAD). Replacing it with another App
	// fails with ErrInUse while a live bot has repositories: their
	// installation IDs belong to the old App. Replacing the key of the
	// same App keeps its CreatedAt.
	SaveGitHubApp(ctx context.Context, app GitHubApp, privateKey []byte) error
	// GetGitHubApp returns ErrNotFound when no App is registered.
	GetGitHubApp(ctx context.Context) (GitHubApp, error)
	// GetGitHubAppKey opens the App's private key. The App ID comes from
	// the same record, so the two always match.
	GetGitHubAppKey(ctx context.Context) (appID int64, key []byte, err error)
	// DeleteGitHubApp forgets the App and its key: ErrInUse while a live
	// bot has repositories, ErrNotFound when there is none.
	DeleteGitHubApp(ctx context.Context) error
	// SetRepositories replaces the bot's repositories as a whole. Binding
	// any needs the App to be registered; an empty ID or name, or a
	// repeated ID or full name, is an error and changes nothing.
	SetRepositories(ctx context.Context, botID string, repos []Repository) error
	// ListRepositories returns the bot's repositories by full name.
	ListRepositories(ctx context.Context, botID string) ([]Repository, error)

	// GetGCP returns the bot's Google Cloud access; a bot that never saved
	// any has the zero GCP.
	GetGCP(ctx context.Context, botID string) (GCP, error)
	// ListGCP returns the saved GCP of every bot that isn't deleted, by bot
	// ID; bots that never saved any are left out.
	ListGCP(ctx context.Context) (map[string]GCP, error)
	// SaveGCPSettings replaces the bot's service account and services, and
	// asks for a permission check (CheckRequestedAt). With revoke it also
	// sets RevokedAt.
	SaveGCPSettings(ctx context.Context, botID string, set GCPSettings, revoke bool) error
	// SaveGCPResources replaces the IDs of the bot's vault and credential;
	// an empty one is none.
	SaveGCPResources(ctx context.Context, botID, vaultID, credentialID string) error
	// RequestGCPCheck asks the process running the bots to check the bot's
	// service account again.
	RequestGCPCheck(ctx context.Context, botID string) error
	// SaveGCPCheck records a check's result, replacing the last one but
	// not the TurnError; the store sets CheckedAt. A deleted bot's is
	// dropped (ErrNotFound).
	SaveGCPCheck(ctx context.Context, botID string, c GCPCheck) error
	// SaveGCPTurnError records why a turn's token couldn't be minted, or
	// clears it with "", leaving the rest of the check as it is.
	SaveGCPTurnError(ctx context.Context, botID, msg string) error
	// GetGCPCheck returns the zero GCPCheck before anything is saved.
	GetGCPCheck(ctx context.Context, botID string) (GCPCheck, error)

	// SaveBotStatus records what the process running the bots says about
	// one, replacing what it said before. The store sets ReportedAt, so a
	// reader can tell a report that is no longer refreshed.
	SaveBotStatus(ctx context.Context, botID string, st BotStatus) error
	// ListBotStatus returns every saved status by bot ID, deleted bots'
	// too.
	ListBotStatus(ctx context.Context) (map[string]BotStatus, error)
	// WatchChanges returns a channel that receives after the bots, their
	// Slack apps and tokens, channels, users, repositories or Google Cloud
	// access (GCP check requests included), the settings or the GitHub App
	// may have changed, whether this process or another changed them.
	// Threads, events, statuses and GCP check results don't count.
	// Notifications are coalesced, may come late (by a second or so) and
	// may be spurious; a reader re-reads what it needs. The channel is closed when ctx is
	// done.
	WatchChanges(ctx context.Context) <-chan struct{}

	// AcquireLease takes the right to run the bots on this store, or fails
	// with ErrLocked while another process holds it. Only one process may
	// run them: Slack spreads an app's events over its connections, so two
	// processes running the same bots would each answer a share of the
	// messages.
	AcquireLease(ctx context.Context) (Lease, error)

	Close() error
}

// Lease is the right to run the bots, held until Release or until it is
// lost.
type Lease interface {
	// Lost is closed when the lease is lost: it couldn't be renewed in
	// time, so another process may have taken it over. The holder must stop
	// running bots. It isn't closed by Release.
	Lost() <-chan struct{}
	// Release gives the lease up, so another process can take it at once.
	Release(ctx context.Context) error
}

// BotStore is the part of the store one bot reads and writes: its threads and
// the Slack events it has seen. Two bots never see each other's.
type BotStore interface {
	// MarkEventSeen reports whether this is the first time eventID was
	// seen, and records it. Concurrent calls with the same ID, from this
	// process or another on the same store, get true exactly once. An ID
	// stays remembered for at least EventRetention.
	MarkEventSeen(ctx context.Context, eventID string) (bool, error)
	// PruneEvents forgets the event IDs first seen more than EventRetention
	// ago and returns how many.
	PruneEvents(ctx context.Context) (int64, error)

	// CreateThread maps the thread to a new session. A thread whose session
	// was archived gets the new one in its place, with Turns, SeenTS and
	// ArchivedAt reset; a thread with an active session is left alone and
	// ErrThreadActive returned, so two racing mentions can't both attach a
	// session and leak one.
	CreateThread(ctx context.Context, key ThreadKey, id agent.SessionID, startedBy string) (Thread, error)
	// GetThread returns archived threads too; check Thread.Archived.
	GetThread(ctx context.Context, key ThreadKey) (Thread, error)
	// TouchThread records activity now, which postpones the idle archive.
	TouchThread(ctx context.Context, key ThreadKey) error
	// FinishTurn adds one to Turns and records activity now. Concurrent
	// calls each count.
	FinishTurn(ctx context.Context, key ThreadKey) error
	// MarkThreadSeen records ts as the newest message the session has been
	// sent.
	MarkThreadSeen(ctx context.Context, key ThreadKey, ts string) error
	// MarkThreadArchived records that the bot archived the thread's
	// session. It is a no-op on a thread already marked, keeping the first
	// time.
	MarkThreadArchived(ctx context.Context, key ThreadKey) error
	// ListIdleThreads returns the active threads with no activity for at
	// least idle, least recently active first.
	ListIdleThreads(ctx context.Context, idle time.Duration) ([]Thread, error)
	// ListActiveThreads returns the threads whose session isn't archived,
	// least recently active first.
	ListActiveThreads(ctx context.Context) ([]Thread, error)
}

// RunState is where a bot's runner is.
type RunState string

const (
	Stopped  RunState = "stopped"
	Starting RunState = "starting"
	Running  RunState = "running"
	// Failed bots are retried while they stay enabled.
	Failed RunState = "error"
)

// BotStatus is what the process running the bots reports about one.
type BotStatus struct {
	State RunState
	// Message says why a bot Failed.
	Message string
	// Since is when it entered State.
	Since time.Time
	// ReportedAt is set by the store when the status is saved.
	ReportedAt time.Time
}

// EventRetention is how long MarkEventSeen remembers an event_id; PruneEvents
// forgets older ones.
//
// Slack retries an event that wasn't acked within 3 seconds up to 3 times:
// nearly immediately, after 1 minute and after 5 minutes. Apps that opt in to
// Delayed Events also get hourly retries for 24 hours after that
// (https://docs.slack.dev/apis/events-api/, "Retries" and "Delayed events
// retry"). The Socket Mode docs give no schedule of their own; its payloads
// are the Events API ones. 48 hours covers even Delayed Events with margin,
// and an event_id record is a few dozen bytes.
const EventRetention = 48 * time.Hour
