package store

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/noi/sibot/internal/client/agent"
)

// NewBotID returns a random (version 4) UUID without hyphens. It is also the
// suffix of the bot's Claude resource names, so it must not change.
func NewBotID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails; it crashes the program instead
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b[:])
}

// ValidBotID reports whether id has the shape NewBotID gives.
func ValidBotID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

type Bot struct {
	ID          string
	Name        string
	Description string
	// Enabled is whether the bot should be running; whether it is, is the
	// runner's business.
	Enabled bool
	// ThreadIdleArchive is zero when the bot uses the global default.
	ThreadIdleArchive time.Duration

	// The bot's Claude resources, empty until made. They are saved with
	// SaveResources, not UpdateBot.
	AgentID, EnvironmentID, MemoryStoreID string
	// PinnedVersion is the agent version new sessions use; 0 follows the
	// latest. Saved with SetPinnedVersion.
	PinnedVersion int
	// Memory is saved with SetMemory.
	Memory MemorySettings
	// ChannelScope and UserScope are saved with SetChannels and SetUsers.
	// A new bot answers in no channel and to every user.
	ChannelScope, UserScope Scope
	// PromptLanguage is the language of the bot's prompts ("en", "ja"),
	// set by CreateBot ("en" when empty) and SetPromptLanguage.
	PromptLanguage string

	// Set by the store.
	CreatedAt, UpdatedAt time.Time
}

// Scope says whom a bot answers: everyone, or only those listed. Under
// ScopeListed an empty list means no one.
type Scope string

const (
	ScopeAll    Scope = "all"
	ScopeListed Scope = "listed"
)

func (s Scope) Valid() bool { return s == ScopeAll || s == ScopeListed }

// MemorySettings are how the bot's memory store is attached to its sessions. The
// store always exists; only an enabled one is attached.
type MemorySettings struct {
	Enabled bool
	// Access is "read_write" or "read_only".
	Access       string
	Instructions string
}

// CheckMemory is SetMemory's validation, shared by the implementations.
func CheckMemory(m MemorySettings) error {
	if m.Access != "read_write" && m.Access != "read_only" {
		return fmt.Errorf("access %q", m.Access)
	}
	return nil
}

// AgentVersion is a version of a bot's agent that sibot made.
type AgentVersion struct {
	Version int
	Summary string
	// FixedVersion and FixedLanguage are the version and language of
	// sibot's fixed system prompt part the agent version was made with.
	FixedVersion  int
	FixedLanguage string
	// Set by the store.
	CreatedAt time.Time
}

// SlackApp is what auth.test said about a bot's Slack app. The tokens are
// kept apart, in SlackTokens, and only the runner reads them.
type SlackApp struct {
	TeamID, TeamName, TeamDomain string
	BotUserID, BotUserName       string
	AppID                        string
	// Set by the store: when the tokens were saved, and which of the
	// optional ones are.
	UpdatedAt                     time.Time
	AppTokenSet, SigningSecretSet bool
}

// SlackTokens are a bot's credentials. The bot token is always needed; the
// app-level token only for Socket Mode, and the signing secret only for the
// Events API over HTTP.
type SlackTokens struct {
	BotToken, AppToken, SigningSecret string
}

// TokenAAD binds a sealed Slack token to its bot and field, so one can't be
// handed out as another.
func TokenAAD(botID, field string) string {
	return "bot/" + botID + "/" + field
}

// Token fields for TokenAAD.
const (
	FieldBotToken      = "slack_bot_token"
	FieldAppToken      = "slack_app_token"
	FieldSigningSecret = "slack_signing_secret"
)

// CheckSlack is SaveSlack's validation, shared by the implementations.
func CheckSlack(app SlackApp, tok SlackTokens) error {
	if app.AppID == "" || tok.BotToken == "" {
		return fmt.Errorf("the app ID and the bot token are required")
	}
	if tok.AppToken == "" && tok.SigningSecret == "" {
		return fmt.Errorf("an app-level token or a signing secret is required")
	}
	return nil
}

// Channel is a channel the bot answers in. Name is for display only, as of
// when it was saved.
type Channel struct {
	ID, Name string
}

// User is a user the bot answers. Name is for display only.
type User struct {
	ID, Name string
}

// Settings are the global defaults; each bot can override some of them.
type Settings struct {
	// ThreadIdleArchive is how long a thread stays quiet before its session
	// is archived, for bots that don't set their own.
	ThreadIdleArchive time.Duration
	// DefaultModel is the model a new bot starts with.
	DefaultModel string
}

const (
	DefaultThreadIdleArchive = 72 * time.Hour
	DefaultModel             = "claude-opus-5-5"
	// MinThreadIdleArchive catches a unit typo like "72s".
	MinThreadIdleArchive = time.Minute
)

// DefaultSettings is what GetSettings returns before anything is saved.
func DefaultSettings() Settings {
	return Settings{ThreadIdleArchive: DefaultThreadIdleArchive, DefaultModel: DefaultModel}
}

// CheckSettings is SaveSettings' validation, shared by the implementations.
func CheckSettings(set Settings) error {
	if set.ThreadIdleArchive < MinThreadIdleArchive {
		return fmt.Errorf("thread_idle_archive %s is shorter than %s", set.ThreadIdleArchive, MinThreadIdleArchive)
	}
	if set.DefaultModel == "" {
		return fmt.Errorf("empty default model")
	}
	return nil
}

// ThreadKey names a thread by its root message, as chat.Inbound.RootTS gives
// it. It is unique within a bot: two bots can be mentioned in one thread, and
// each holds its own session there.
type ThreadKey struct {
	TeamID    string
	ChannelID string
	RootTS    string
}

func (k ThreadKey) String() string {
	return k.TeamID + "/" + k.ChannelID + "/" + k.RootTS
}

type Thread struct {
	Key          ThreadKey
	SessionID    agent.SessionID
	CreatedAt    time.Time
	LastActiveAt time.Time
	// ArchivedAt is zero while the session is active.
	ArchivedAt time.Time
	// SeenTS is the newest message in the thread that the session has been
	// sent, empty before the first turn.
	SeenTS string
	// StartedBy is the user whose message started the session.
	StartedBy string
	// Turns counts the session's finished turns.
	Turns int
}

func (t Thread) Archived() bool {
	return !t.ArchivedAt.IsZero()
}

// BotThread is a thread together with the bot it belongs to.
type BotThread struct {
	BotID string
	Thread
}

// GitHubApp is sibot's one App. Its private key is kept apart, sealed, and
// read only with GetGitHubAppKey.
type GitHubApp struct {
	AppID int64
	Slug  string
	// Set by the store.
	KeyUpdatedAt, CreatedAt time.Time
}

// AppKeyAAD binds the App's sealed private key to the App.
func AppKeyAAD(appID int64) string {
	return "github_app/" + strconv.FormatInt(appID, 10) + "/private_key"
}

// Repository is a GitHub repository a bot mounts in its sessions.
type Repository struct {
	ID string
	// FullName is "owner/name".
	FullName       string
	InstallationID int64
	// Permission is "read" or "write", on the repository's contents.
	Permission string
	// Branch or Commit, or neither for the default branch.
	Branch, Commit string
	// MountPath is empty for /workspace/<name>.
	MountPath string
}

// GCPSettings are how a bot investigates Google Cloud: the service account
// it acts as, and which services it may call. What a service's settings mean
// is internal/gcpaccess's catalog's business; the store keeps them as they
// are.
type GCPSettings struct {
	// ServiceAccount is the email of the investigation service account
	// sibot impersonates for the bot; empty for none.
	ServiceAccount string
	// Services are by catalog key. A turned-off service keeps its settings.
	Services map[string]GCPService
}

type GCPService struct {
	Enabled bool
	// Settings are by the catalog's field key; a single value is a list
	// of one.
	Settings map[string][]string
}

// AnyEnabled reports whether any service is on.
func (s GCPSettings) AnyEnabled() bool {
	for _, svc := range s.Services {
		if svc.Enabled {
			return true
		}
	}
	return false
}

// GCP is a bot's Google Cloud access as saved.
type GCP struct {
	GCPSettings
	// VaultID and CredentialID are the bot's vault and the credential in
	// it that holds the token; empty when not made (the credential exists
	// only while a service is on). Saved with SaveGCPResources.
	VaultID, CredentialID string
	// CheckRequestedAt is when a permission check was last asked for; the
	// process running the bots answers it with SaveGCPCheck.
	CheckRequestedAt time.Time
	// RevokedAt is when access was last narrowed (a service turned off, or
	// the service account replaced): turns that began before it ran with
	// access they no longer have.
	RevokedAt time.Time
	UpdatedAt time.Time
}

// CheckPending reports whether a check was asked for after c answered the
// last one.
func (g GCP) CheckPending(c GCPCheck) bool {
	return g.CheckRequestedAt.After(c.RequestedAt)
}

// GCPCheck is what the process running the bots found about a bot's
// service account: whether it holds what the enabled services need, and
// nothing the disabled ones would.
type GCPCheck struct {
	// RequestedAt is the GCP.CheckRequestedAt the check answers.
	RequestedAt time.Time
	// CheckedAt is set by the store; zero when no check ran yet.
	CheckedAt time.Time
	// Error says why the check couldn't run at all, such as a token that
	// couldn't be minted.
	Error    string
	Findings []GCPFinding
	// TurnError is why the token couldn't be minted before the bot's last
	// turn that tried, empty once one succeeds. Saved with
	// SaveGCPTurnError, apart from the rest.
	TurnError   string
	TurnErrorAt time.Time
}

// GCPFinding is the check of one resource named in a service's settings.
type GCPFinding struct {
	Service, Field, Resource string
	// Missing are the permissions an enabled service needs and the service
	// account lacks.
	Missing []string `json:",omitempty"`
	// Unneeded are the permissions a disabled service would use and the
	// service account still holds.
	Unneeded []string `json:",omitempty"`
	// Error says why the resource couldn't be checked.
	Error string `json:",omitempty"`
}
