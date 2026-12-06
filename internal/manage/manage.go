// Package manage creates, edits and deletes bots together with the Claude
// resources sibot makes for each of them: one agent, one environment and one
// memory store, named sibot-{agent,env,memory}-<bot id>. The Managed Agents
// API stays the source of truth for those; the store keeps their IDs and
// sibot's own settings.
package manage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/noi/sibot/internal/bot"
	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/gcpaccess"
	"github.com/noi/sibot/internal/store"
)

// Store is the part of store.Store manage uses.
type Store interface {
	CreateBot(ctx context.Context, b store.Bot) (store.Bot, error)
	GetBot(ctx context.Context, id string) (store.Bot, error)
	UpdateBot(ctx context.Context, b store.Bot) error
	DeleteBot(ctx context.Context, id string) error
	SaveResources(ctx context.Context, botID, agentID, environmentID, memoryStoreID string) error
	SetPinnedVersion(ctx context.Context, botID string, version int) error
	SetMemory(ctx context.Context, botID string, m store.MemorySettings) error
	SetPromptLanguage(ctx context.Context, botID, lang string) error
	RecordAgentVersion(ctx context.Context, botID string, v store.AgentVersion) error
	ListAgentVersions(ctx context.Context, botID string) (map[int]store.AgentVersion, error)
	GetSettings(ctx context.Context) (store.Settings, error)
	GetGCP(ctx context.Context, botID string) (store.GCP, error)
	ListGCP(ctx context.Context) (map[string]store.GCP, error)
	SaveGCPSettings(ctx context.Context, botID string, set store.GCPSettings, revoke bool) error
	SaveGCPResources(ctx context.Context, botID, vaultID, credentialID string) error
	RequestGCPCheck(ctx context.Context, botID string) error
	GetGCPCheck(ctx context.Context, botID string) (store.GCPCheck, error)
	Bot(id string) store.BotStore
}

// API is the part of the Managed Agents API manage uses besides sessions.
type API interface {
	agent.Resources
	agent.Vaults
}

var _ Store = store.Store(nil)

var (
	// ErrInvalid wraps every validation error, so callers can tell a bad
	// request from a failure.
	ErrInvalid = errors.New("invalid")
	// ErrIncomplete is returned when a bot's Claude resources aren't all
	// made yet; EnsureResources finishes them.
	ErrIncomplete = errors.New("the bot's Claude resources aren't all made; retry to finish them")
)

// Limits on what people type in.
const (
	maxName         = 80
	maxDescription  = 500
	maxPrompt       = 100_000
	maxInstructions = 4096 // the API's limit for a memory store's instructions
	maxSummary      = 200
	maxHosts        = 100
)

type Service struct {
	store Store
	api   API
	agent agent.Client
	log   *slog.Logger
}

func New(st Store, api API, ag agent.Client, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: st, api: api, agent: ag, log: log}
}

func agentName(id string) string  { return "sibot-agent-" + id }
func envName(id string) string    { return "sibot-env-" + id }
func memoryName(id string) string { return "sibot-memory-" + id }

// metadata marks a resource as this bot's in the Console; the name already
// carries the ID, but the bot's name in the description is what people read.
func metadata(id string) map[string]string { return map[string]string{"sibot_bot_id": id} }

// NewBot is what a bot is created with.
type NewBot struct {
	Name, Description string
	Model             string
	Tools             []string
	// Prompt is the bot's part of the system prompt.
	Prompt string
	// Language is the prompts' language, one of Languages; empty is
	// DefaultLanguage.
	Language string
}

// Defaults are what the new bot form starts with, for a bot whose prompts
// are in lang.
func (s *Service) Defaults(ctx context.Context, lang string) (NewBot, error) {
	set, err := s.store.GetSettings(ctx)
	if err != nil {
		return NewBot{}, err
	}
	return NewBot{Model: set.DefaultModel, Tools: slices.Clone(DefaultTools), Prompt: DefaultPrompt(lang), Language: lang}, nil
}

// Create saves a new bot, stopped and with no channels, and makes its Claude
// resources: an environment with no network hosts, a detached memory store
// and an agent. The bot is saved first, so a failure partway leaves a bot
// whose missing resources EnsureResources makes, rather than resources no
// bot knows about.
func (s *Service) Create(ctx context.Context, nb NewBot) (store.Bot, error) {
	if err := validateBot(nb.Name, nb.Description); err != nil {
		return store.Bot{}, err
	}
	if err := validateAgent(nb.Model, nb.Tools, nb.Prompt); err != nil {
		return store.Bot{}, err
	}
	nb.Language = cmp.Or(nb.Language, DefaultLanguage)
	if !validLanguage(nb.Language) {
		return store.Bot{}, fmt.Errorf("%w: language %q (one of %s)", ErrInvalid, nb.Language, strings.Join(Languages, ", "))
	}
	b, err := s.store.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: nb.Name, Description: nb.Description, PromptLanguage: nb.Language})
	if errors.Is(err, store.ErrNameTaken) {
		return store.Bot{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err != nil {
		return store.Bot{}, err
	}
	return s.ensure(ctx, b, nb)
}

// EnsureResources makes whichever of the bot's resources Create didn't get
// to, finding them by name first in case they were made but not saved. The
// agent gets the default settings.
func (s *Service) EnsureResources(ctx context.Context, id string) (store.Bot, error) {
	b, err := s.store.GetBot(ctx, id)
	if err != nil {
		return store.Bot{}, err
	}
	nb, err := s.Defaults(ctx, b.PromptLanguage)
	if err != nil {
		return store.Bot{}, err
	}
	return s.ensure(ctx, b, nb)
}

func (s *Service) ensure(ctx context.Context, b store.Bot, nb NewBot) (store.Bot, error) {
	desc := "sibot bot " + b.Name
	if b.EnvironmentID == "" {
		e, found, err := s.api.FindEnvironmentByName(ctx, envName(b.ID))
		if err == nil && !found {
			e, err = s.api.CreateEnvironment(ctx, agent.EnvironmentDef{
				Name: envName(b.ID), Description: desc, Metadata: metadata(b.ID),
				Config: agent.CloudConfig(agent.Networking{Type: agent.Limited}),
			})
		}
		if err != nil {
			return b, fmt.Errorf("make environment of bot %s: %w", b.ID, err)
		}
		if err := s.store.SaveResources(ctx, b.ID, "", e.ID, ""); err != nil {
			return b, err
		}
		b.EnvironmentID = e.ID
	}
	if b.MemoryStoreID == "" {
		m, found, err := s.api.FindMemoryStoreByName(ctx, memoryName(b.ID))
		if err == nil && !found {
			m, err = s.api.CreateMemoryStore(ctx, agent.MemoryStoreDef{Name: memoryName(b.ID), Description: desc, Metadata: metadata(b.ID)})
		}
		if err != nil {
			return b, fmt.Errorf("make memory store of bot %s: %w", b.ID, err)
		}
		if err := s.store.SaveResources(ctx, b.ID, "", "", m.ID); err != nil {
			return b, err
		}
		b.MemoryStoreID = m.ID
	}
	if b.AgentID == "" {
		ref, found, err := s.api.FindAgentByName(ctx, agentName(b.ID))
		made := false
		if err == nil && !found {
			ref, err = s.api.CreateAgent(ctx, agentDef(b, nb.Model, nb.Tools, nb.Prompt, store.GCPSettings{}))
			made = err == nil
		}
		if err != nil {
			return b, fmt.Errorf("make agent of bot %s: %w", b.ID, err)
		}
		if made {
			if err := s.store.RecordAgentVersion(ctx, b.ID, store.AgentVersion{Version: ref.Version, Summary: "Created", FixedVersion: FixedVersion, FixedLanguage: b.PromptLanguage}); err != nil {
				return b, err
			}
		}
		if err := s.store.SaveResources(ctx, b.ID, ref.ID, "", ""); err != nil {
			return b, err
		}
		b.AgentID = ref.ID
	}
	return b, nil
}

func agentDef(b store.Bot, model string, tools []string, prompt string, gcp store.GCPSettings) agent.AgentDef {
	def := agent.AgentDef{
		Name: agentName(b.ID), Description: "sibot bot " + b.Name, Metadata: metadata(b.ID),
		Model: model, System: composePrompt(prompt, b.PromptLanguage, gcp),
	}
	for _, t := range tools {
		// sibot has no approval UI: a tool waiting for approval would stall
		// the session.
		def.Tools = append(def.Tools, agent.Tool{Name: t, Permission: agent.AlwaysAllow})
	}
	return def
}

func complete(b store.Bot) bool {
	return b.AgentID != "" && b.EnvironmentID != "" && b.MemoryStoreID != ""
}

// Rename saves b's name, description and idle archive. The environment's
// description follows the name at once; the agent's follows on its next
// save, since changing it now would make a version nobody asked for.
func (s *Service) Rename(ctx context.Context, b store.Bot) error {
	if err := validateBot(b.Name, b.Description); err != nil {
		return err
	}
	if b.ThreadIdleArchive != 0 && b.ThreadIdleArchive < store.MinThreadIdleArchive {
		return fmt.Errorf("%w: thread idle archive is shorter than %s", ErrInvalid, store.MinThreadIdleArchive)
	}
	old, err := s.store.GetBot(ctx, b.ID)
	if err != nil {
		return err
	}
	if err := s.store.UpdateBot(ctx, b); errors.Is(err, store.ErrNameTaken) {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	} else if err != nil {
		return err
	}
	if old.Name != b.Name && b.EnvironmentID != "" {
		// Config left out keeps the environment's network settings.
		if _, err := s.api.UpdateEnvironment(ctx, b.EnvironmentID, agent.EnvironmentDef{
			Name: envName(b.ID), Description: "sibot bot " + b.Name, Metadata: metadata(b.ID),
		}); err != nil {
			s.log.WarnContext(ctx, "manage: update environment description", "bot", b.ID, "err", err)
		}
	}
	return nil
}

// SessionSpec is what the bot's new sessions are created with. It is the
// fleet's Sessions.
func (s *Service) SessionSpec(ctx context.Context, id string) (bot.SessionSpec, error) {
	b, err := s.store.GetBot(ctx, id)
	if err != nil {
		return bot.SessionSpec{}, err
	}
	if !complete(b) {
		return bot.SessionSpec{}, ErrIncomplete
	}
	spec := bot.SessionSpec{Agent: agent.AgentRef{ID: b.AgentID, Version: b.PinnedVersion}, EnvironmentID: b.EnvironmentID}
	g, err := s.store.GetGCP(ctx, id)
	if err != nil {
		return bot.SessionSpec{}, err
	}
	if g.AnyEnabled() && g.CredentialID != "" {
		spec.VaultIDs = []string{g.VaultID}
	}
	if b.Memory.Enabled {
		spec.MemoryStoreID = b.MemoryStoreID
		spec.MemoryAccess = agent.MemoryAccess(b.Memory.Access)
		spec.MemoryInstructions = b.Memory.Instructions
	}
	return spec, nil
}

// Version is one version of a bot's agent.
type Version struct {
	agent.AgentVersion
	// BySibot is false for a version made outside sibot (in the Console).
	BySibot bool
	// Summary is what the person who saved it said; empty for one made
	// outside sibot.
	Summary string
	// Prompt is the bot's part of the system prompt. When FixedVersion is
	// 0 the prompt doesn't end with any fixed part sibot knows, and Prompt
	// is all of it.
	Prompt        string
	FixedVersion  int
	FixedLanguage string
}

type AgentState struct {
	ID string
	// Versions are newest first.
	Versions []Version
	// Pinned is the version new sessions use; 0 follows the latest.
	Pinned int
	// ChangedOutside is true when the newest version wasn't made by sibot.
	ChangedOutside bool
	// FixedOutdated is true when the newest version doesn't have the
	// current fixed part in the bot's language; the next save brings it in.
	FixedOutdated bool
	// Language is the bot's prompt language.
	Language string
	// Fixed is the current fixed part in Language, with the sections of the
	// bot's enabled GCP services, shown read-only.
	Fixed        string
	FixedVersion int
}

func (s *Service) Agent(ctx context.Context, id string) (AgentState, error) {
	b, err := s.store.GetBot(ctx, id)
	if err != nil {
		return AgentState{}, err
	}
	if b.AgentID == "" {
		return AgentState{}, ErrIncomplete
	}
	api, err := s.api.ListAgentVersions(ctx, b.AgentID)
	if err != nil {
		return AgentState{}, err
	}
	ours, err := s.store.ListAgentVersions(ctx, id)
	if err != nil {
		return AgentState{}, err
	}
	g, err := s.store.GetGCP(ctx, id)
	if err != nil {
		return AgentState{}, err
	}
	fixed := fixedText(FixedVersion, b.PromptLanguage, g.GCPSettings)
	st := AgentState{
		ID: b.AgentID, Pinned: b.PinnedVersion, Language: b.PromptLanguage,
		Fixed: fixed, FixedVersion: FixedVersion,
	}
	for _, v := range api {
		rec, by := ours[v.Version]
		prompt, fixed, lang, _ := splitPrompt(v.System)
		st.Versions = append(st.Versions, Version{
			AgentVersion: v, BySibot: by, Summary: rec.Summary, Prompt: prompt, FixedVersion: fixed, FixedLanguage: lang,
		})
	}
	if len(st.Versions) > 0 {
		latest := st.Versions[0]
		st.ChangedOutside = !latest.BySibot
		// Every version ships in every language, so the newest in the
		// bot's language is FixedVersion. A version in another language
		// (the setting changed without a save) counts as outdated too.
		// So does one without the GCP sections the settings call for.
		st.FixedOutdated = latest.FixedVersion != FixedVersion || latest.FixedLanguage != b.PromptLanguage ||
			!strings.HasSuffix(strings.TrimSpace(latest.System), fixed)
	}
	return st, nil
}

// AgentEdit is a new version of the bot's agent.
type AgentEdit struct {
	Model   string
	Tools   []string
	Prompt  string
	Summary string
	// Language changes the bot's prompt language; empty keeps it.
	Language string
}

// SaveAgent makes a new version of the bot's agent from e, with the current
// fixed part. base is the version the edit started from: if the agent has
// moved on since (someone saved, here or in the Console), it fails with
// agent.ErrConflict instead of overwriting that.
func (s *Service) SaveAgent(ctx context.Context, id string, e AgentEdit, base int) (int, error) {
	if err := validateAgent(e.Model, e.Tools, e.Prompt); err != nil {
		return 0, err
	}
	if utf8.RuneCountInString(e.Summary) > maxSummary {
		return 0, fmt.Errorf("%w: summary is longer than %d characters", ErrInvalid, maxSummary)
	}
	if base < 1 {
		return 0, fmt.Errorf("%w: the version the edit started from is required", ErrInvalid)
	}
	b, err := s.store.GetBot(ctx, id)
	if err != nil {
		return 0, err
	}
	if b.AgentID == "" {
		return 0, ErrIncomplete
	}
	if e.Language != "" && !validLanguage(e.Language) {
		return 0, fmt.Errorf("%w: language %q (one of %s)", ErrInvalid, e.Language, strings.Join(Languages, ", "))
	}
	g, err := s.store.GetGCP(ctx, id)
	if err != nil {
		return 0, err
	}
	oldLang := b.PromptLanguage
	b.PromptLanguage = cmp.Or(e.Language, b.PromptLanguage)
	ref, err := s.api.UpdateAgent(ctx, b.AgentID, agentDef(b, e.Model, e.Tools, e.Prompt, g.GCPSettings), base)
	if err != nil {
		return 0, err
	}
	// Saved only once the agent has it, so the setting never names a
	// language the agent's prompt isn't in.
	if b.PromptLanguage != oldLang {
		if err := s.store.SetPromptLanguage(ctx, id, b.PromptLanguage); err != nil {
			return 0, err
		}
	}
	if ref.Version == base {
		return base, nil // nothing changed, so the API made no new version
	}
	summary := strings.TrimSpace(e.Summary)
	if summary == "" {
		summary = "Edited"
	}
	if err := s.store.RecordAgentVersion(ctx, id, store.AgentVersion{Version: ref.Version, Summary: summary, FixedVersion: FixedVersion, FixedLanguage: b.PromptLanguage}); err != nil {
		return 0, err
	}
	return ref.Version, nil
}

// Pin makes new sessions use version; 0 follows the latest.
func (s *Service) Pin(ctx context.Context, id string, version int) error {
	if version != 0 {
		st, err := s.Agent(ctx, id)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(st.Versions, func(v Version) bool { return v.Version == version }) {
			return fmt.Errorf("%w: the agent has no version %d", ErrInvalid, version)
		}
	}
	return s.store.SetPinnedVersion(ctx, id, version)
}

func (s *Service) Networking(ctx context.Context, id string) (agent.Networking, error) {
	b, err := s.store.GetBot(ctx, id)
	if err != nil {
		return agent.Networking{}, err
	}
	if b.EnvironmentID == "" {
		return agent.Networking{}, ErrIncomplete
	}
	e, err := s.api.GetEnvironment(ctx, b.EnvironmentID)
	if err != nil {
		return agent.Networking{}, err
	}
	return agent.ParseNetworking(e.Config)
}

// SetNetworking replaces the environment's network settings. New sessions
// get them; running ones keep their sandbox. The hosts of the bot's
// enabled GCP services stay allowed whatever n says: the GCP settings own
// them.
func (s *Service) SetNetworking(ctx context.Context, id string, n agent.Networking) error {
	if err := validateNetworking(n); err != nil {
		return err
	}
	b, err := s.store.GetBot(ctx, id)
	if err != nil {
		return err
	}
	if b.EnvironmentID == "" {
		return ErrIncomplete
	}
	g, err := s.store.GetGCP(ctx, id)
	if err != nil {
		return err
	}
	n.AllowedHosts = gcpaccess.WithHosts(n.AllowedHosts, gcpaccess.Enabled(g.GCPSettings))
	if err := validateNetworking(n); err != nil {
		return err
	}
	_, err = s.api.UpdateEnvironment(ctx, b.EnvironmentID, agent.EnvironmentDef{
		Name: envName(b.ID), Description: "sibot bot " + b.Name, Metadata: metadata(b.ID), Config: agent.CloudConfig(n),
	})
	return err
}

// SetMemory changes whether and how new sessions get the bot's memory store.
func (s *Service) SetMemory(ctx context.Context, id string, m store.MemorySettings) error {
	switch agent.MemoryAccess(m.Access) {
	case agent.ReadWrite, agent.ReadOnly:
	default:
		return fmt.Errorf("%w: memory access %q", ErrInvalid, m.Access)
	}
	if utf8.RuneCountInString(m.Instructions) > maxInstructions {
		return fmt.Errorf("%w: memory instructions are longer than %d characters", ErrInvalid, maxInstructions)
	}
	return s.store.SetMemory(ctx, id, m)
}

func (s *Service) Memories(ctx context.Context, id string) ([]agent.Memory, error) {
	b, err := s.store.GetBot(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.MemoryStoreID == "" {
		return nil, ErrIncomplete
	}
	return s.api.ListMemories(ctx, b.MemoryStoreID)
}

// Delete archives the bot's sessions, agent and environment, deletes its
// vault, and archives its memory store, or deletes it when deleteMemory is
// set, then marks the bot deleted. Stop the bot first. A failure leaves the bot in place, so
// Delete can be run again; resources already archived are skipped.
func (s *Service) Delete(ctx context.Context, id string, deleteMemory bool) error {
	b, err := s.store.GetBot(ctx, id)
	if err != nil {
		return err
	}
	bs := s.store.Bot(id)
	threads, err := bs.ListActiveThreads(ctx)
	if err != nil {
		return err
	}
	for _, t := range threads {
		if err := s.agent.ArchiveSession(ctx, t.SessionID); err != nil && !gone(err) {
			return fmt.Errorf("archive session %s of bot %s: %w", t.SessionID, id, err)
		}
		if err := bs.MarkThreadArchived(ctx, t.Key); err != nil {
			return err
		}
	}
	if b.AgentID != "" {
		if err := s.api.ArchiveAgent(ctx, b.AgentID); err != nil && !gone(err) {
			return err
		}
	}
	if b.EnvironmentID != "" {
		if err := s.api.ArchiveEnvironment(ctx, b.EnvironmentID); err != nil && !gone(err) {
			return err
		}
	}
	g, err := s.store.GetGCP(ctx, id)
	if err != nil {
		return err
	}
	if g.VaultID != "" {
		if err := s.api.DeleteVault(ctx, g.VaultID); err != nil && !gone(err) {
			return err
		}
	}
	if b.MemoryStoreID != "" {
		op := s.api.ArchiveMemoryStore
		if deleteMemory {
			op = s.api.DeleteMemoryStore
		}
		if err := op(ctx, b.MemoryStoreID); err != nil && !gone(err) {
			return err
		}
	}
	return s.store.DeleteBot(ctx, id)
}

// gone is true for a resource that no longer exists, or is archived
// already, which is what deleting wanted.
func gone(err error) bool { return errors.Is(err, agent.ErrNotFound) }

func validateBot(name, description string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return fmt.Errorf("%w: name is required", ErrInvalid)
	case name != strings.TrimSpace(name):
		return fmt.Errorf("%w: name has leading or trailing spaces", ErrInvalid)
	case utf8.RuneCountInString(name) > maxName:
		return fmt.Errorf("%w: name is longer than %d characters", ErrInvalid, maxName)
	case utf8.RuneCountInString(description) > maxDescription:
		return fmt.Errorf("%w: description is longer than %d characters", ErrInvalid, maxDescription)
	}
	return nil
}

func validateAgent(model string, tools []string, prompt string) error {
	if strings.TrimSpace(model) == "" {
		return fmt.Errorf("%w: model is required", ErrInvalid)
	}
	seen := map[string]bool{}
	for _, t := range tools {
		if !slices.Contains(KnownTools, t) {
			return fmt.Errorf("%w: unknown tool %q", ErrInvalid, t)
		}
		if seen[t] {
			return fmt.Errorf("%w: tool %q listed twice", ErrInvalid, t)
		}
		seen[t] = true
	}
	if utf8.RuneCountInString(prompt) > maxPrompt {
		return fmt.Errorf("%w: prompt is longer than %d characters", ErrInvalid, maxPrompt)
	}
	return nil
}

// hostRE is what the environment's allowed_hosts accept: a bare hostname,
// optionally with a leading "*." wildcard. The admin UI checks the same.
var hostRE = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func validateNetworking(n agent.Networking) error {
	switch n.Type {
	case agent.Limited, agent.Unrestricted:
	default:
		return fmt.Errorf("%w: networking type %q", ErrInvalid, n.Type)
	}
	if len(n.AllowedHosts) > maxHosts {
		return fmt.Errorf("%w: more than %d allowed hosts", ErrInvalid, maxHosts)
	}
	seen := map[string]bool{}
	for _, h := range n.AllowedHosts {
		if !hostRE.MatchString(h) {
			return fmt.Errorf("%w: %q is not a bare hostname (no scheme, port or path; lowercase; wildcards only as a leading \"*.\")", ErrInvalid, h)
		}
		if seen[h] {
			return fmt.Errorf("%w: host %q listed twice", ErrInvalid, h)
		}
		seen[h] = true
	}
	return nil
}
