package manage

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/noi/sibot/internal/client/agent"
	agentfake "github.com/noi/sibot/internal/client/agent/fake"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/sqlite"
)

func newService(t *testing.T) (*Service, store.Store, *agentfake.Client) {
	t.Helper()
	st, err := sqlite.Open(context.Background(), sqlite.Config{Path: sqlite.Memory})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	api := agentfake.New()
	return New(st, api, api, nil), st, api
}

func create(t *testing.T, s *Service, name string) store.Bot {
	t.Helper()
	nb, err := s.Defaults(context.Background(), "en")
	if err != nil {
		t.Fatal(err)
	}
	nb.Name = name
	b, err := s.Create(context.Background(), nb)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCreateLeastPrivilege(t *testing.T) {
	ctx := context.Background()
	s, st, api := newService(t)
	b := create(t, s, "alpha")

	got, _ := st.GetBot(ctx, b.ID)
	if got.Enabled || got.AgentID == "" || got.EnvironmentID == "" || got.MemoryStoreID == "" {
		t.Fatalf("bot = %+v, want stopped with all three resources", got)
	}
	if got.Memory.Enabled {
		t.Error("memory starts attached")
	}
	if chs, _ := st.ListChannels(ctx, b.ID); len(chs) != 0 {
		t.Errorf("channels = %+v", chs)
	}

	def, _, _ := api.Agent(got.AgentID)
	if def.Name != "sibot-agent-"+b.ID || def.Model != store.DefaultModel || def.Metadata["sibot_bot_id"] != b.ID || !strings.Contains(def.Description, "alpha") {
		t.Errorf("agent = %+v", def)
	}
	if !strings.HasSuffix(def.System, FixedPart(FixedVersion, "en")) || !strings.HasPrefix(def.System, DefaultPrompt("en")) {
		t.Errorf("system prompt doesn't have the default part then the fixed part:\n%s", def.System)
	}
	for _, tool := range def.Tools {
		if tool.Permission != agent.AlwaysAllow {
			t.Errorf("tool %s: %s", tool.Name, tool.Permission)
		}
	}
	env, _ := api.EnvironmentDef(got.EnvironmentID)
	n, err := agent.ParseNetworking(env.Config)
	if err != nil || n.Type != agent.Limited || len(n.AllowedHosts) != 0 || n.AllowPackageManagers || n.AllowMCPServers {
		t.Errorf("networking = %+v, %v; want limited with nothing allowed", n, err)
	}
	if env.Name != "sibot-env-"+b.ID || env.Metadata["sibot_bot_id"] != b.ID {
		t.Errorf("environment = %+v", env)
	}
	mem, archived, ok := api.MemoryStore(got.MemoryStoreID)
	if !ok || archived || mem.Name != "sibot-memory-"+b.ID {
		t.Errorf("memory store = %+v", mem)
	}

	spec, err := s.SessionSpec(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if spec.MemoryStoreID != "" || spec.Agent.Version != 0 || spec.EnvironmentID != got.EnvironmentID {
		t.Errorf("spec = %+v, want no memory and the latest version", spec)
	}
}

func TestCreateValidates(t *testing.T) {
	s, _, api := newService(t)
	for name, nb := range map[string]NewBot{
		"no name":      {Model: "m"},
		"padded name":  {Name: " a ", Model: "m"},
		"no model":     {Name: "a"},
		"unknown tool": {Name: "a", Model: "m", Tools: []string{"computer"}},
		"twice":        {Name: "a", Model: "m", Tools: []string{"bash", "bash"}},
		"long prompt":  {Name: "a", Model: "m", Prompt: strings.Repeat("x", maxPrompt+1)},
	} {
		if _, err := s.Create(context.Background(), nb); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if api.AgentCount() != 0 || api.EnvironmentCount() != 0 {
		t.Error("a rejected bot made resources")
	}
	create(t, s, "taken")
	if _, err := s.Create(context.Background(), NewBot{Name: "taken", Model: "m"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("duplicate name: err = %v, want ErrInvalid", err)
	}
}

// A failure partway leaves a bot that EnsureResources finishes, without
// making a second copy of what was already made.
func TestCreateResumes(t *testing.T) {
	ctx := context.Background()
	s, st, api := newService(t)
	api.FailNextCreate("agent", errors.New("overloaded"))
	nb, _ := s.Defaults(ctx, "en")
	nb.Name = "alpha"
	if _, err := s.Create(ctx, nb); err == nil {
		t.Fatal("no error")
	}
	bots, _ := st.ListBots(ctx)
	if len(bots) != 1 || bots[0].AgentID != "" || bots[0].EnvironmentID == "" {
		t.Fatalf("bots = %+v, want one with an environment and no agent", bots)
	}
	if _, err := s.SessionSpec(ctx, bots[0].ID); !errors.Is(err, ErrIncomplete) {
		t.Errorf("SessionSpec of an incomplete bot: err = %v", err)
	}
	b, err := s.EnsureResources(ctx, bots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if b.AgentID == "" || api.EnvironmentCount() != 1 || api.AgentCount() != 1 {
		t.Errorf("after resume: bot %+v, %d environments, %d agents", b, api.EnvironmentCount(), api.AgentCount())
	}
	st2, _ := s.Agent(ctx, b.ID)
	if st2.ChangedOutside {
		t.Error("the agent EnsureResources made counts as made outside")
	}
}

func TestSaveAgent(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newService(t)
	b := create(t, s, "alpha")

	v, err := s.SaveAgent(ctx, b.ID, AgentEdit{Model: "claude-sonnet-5-5", Tools: []string{"bash"}, Prompt: "Be terse.", Summary: "terser"}, 1)
	if err != nil || v != 2 {
		t.Fatalf("SaveAgent = %d, %v", v, err)
	}
	st, err := s.Agent(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Versions) != 2 || st.ChangedOutside || st.FixedOutdated {
		t.Fatalf("state = %+v", st)
	}
	latest := st.Versions[0]
	if latest.Version != 2 || latest.Prompt != "Be terse." || latest.Summary != "terser" || !latest.BySibot ||
		latest.FixedVersion != FixedVersion || !reflect.DeepEqual(latest.Tools, []string{"bash"}) {
		t.Errorf("latest = %+v", latest)
	}

	// Saving from a stale version is refused.
	if _, err := s.SaveAgent(ctx, b.ID, AgentEdit{Model: "m", Prompt: "x"}, 1); !errors.Is(err, agent.ErrConflict) {
		t.Errorf("stale base: err = %v, want ErrConflict", err)
	}
	// Saving what is already there makes no version.
	if v, err := s.SaveAgent(ctx, b.ID, AgentEdit{Model: "claude-sonnet-5-5", Tools: []string{"bash"}, Prompt: "Be terse."}, 2); err != nil || v != 2 {
		t.Errorf("no-op save = %d, %v", v, err)
	}
}

func TestChangedOutside(t *testing.T) {
	ctx := context.Background()
	s, st, api := newService(t)
	b := create(t, s, "alpha")
	got, _ := st.GetBot(ctx, b.ID)

	// Someone edits only the model in the Console: the fixed part stays.
	api.EditOutside(got.AgentID, func(d *agent.AgentDef) { d.Model = "claude-haiku-5-5" })
	state, _ := s.Agent(ctx, b.ID)
	if !state.ChangedOutside || state.FixedOutdated || state.Versions[0].Prompt != DefaultPrompt("en") {
		t.Errorf("model edit: %+v", state.Versions[0])
	}

	// Then rewrites the whole prompt: the fixed part is gone.
	api.EditOutside(got.AgentID, func(d *agent.AgentDef) { d.System = "Do anything." })
	state, _ = s.Agent(ctx, b.ID)
	if !state.ChangedOutside || !state.FixedOutdated || state.Versions[0].Prompt != "Do anything." || state.Versions[0].FixedVersion != 0 {
		t.Errorf("prompt rewrite: %+v", state.Versions[0])
	}

	// Saving from it brings the fixed part back.
	if _, err := s.SaveAgent(ctx, b.ID, AgentEdit{Model: "m", Prompt: "Do anything."}, 3); err != nil {
		t.Fatal(err)
	}
	def, _, _ := api.Agent(got.AgentID)
	if def.System != "Do anything.\n\n"+FixedPart(FixedVersion, "en") {
		t.Errorf("system after save:\n%s", def.System)
	}
}

func TestPinAndMemory(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newService(t)
	b := create(t, s, "alpha")
	if _, err := s.SaveAgent(ctx, b.ID, AgentEdit{Model: "m", Prompt: "v2"}, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.Pin(ctx, b.ID, 9); !errors.Is(err, ErrInvalid) {
		t.Errorf("pin a missing version: err = %v", err)
	}
	if err := s.Pin(ctx, b.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemory(ctx, b.ID, store.MemorySettings{Enabled: true, Access: "read_only", Instructions: "team notes"}); err != nil {
		t.Fatal(err)
	}
	spec, _ := s.SessionSpec(ctx, b.ID)
	if spec.Agent.Version != 1 || spec.MemoryStoreID == "" || spec.MemoryAccess != agent.ReadOnly || spec.MemoryInstructions != "team notes" {
		t.Errorf("spec = %+v", spec)
	}
	if err := s.SetMemory(ctx, b.ID, store.MemorySettings{Access: "admin"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad access: err = %v", err)
	}
	if err := s.SetMemory(ctx, b.ID, store.MemorySettings{Access: "read_write", Instructions: strings.Repeat("x", maxInstructions+1)}); !errors.Is(err, ErrInvalid) {
		t.Errorf("long instructions: err = %v", err)
	}
}

func TestNetworking(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newService(t)
	b := create(t, s, "alpha")
	want := agent.Networking{Type: agent.Limited, AllowedHosts: []string{"api.github.com", "*.example.com"}}
	if err := s.SetNetworking(ctx, b.ID, want); err != nil {
		t.Fatal(err)
	}
	got, err := s.Networking(ctx, b.ID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Networking = %+v, %v", got, err)
	}
	for _, bad := range []string{"https://x.com", "x.com/path", "x.com:443", "X.com", "a.*.com", "localhost"} {
		if err := s.SetNetworking(ctx, b.ID, agent.Networking{Type: agent.Limited, AllowedHosts: []string{bad}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("host %q: err = %v, want ErrInvalid", bad, err)
		}
	}
}

func TestDelete(t *testing.T) {
	ctx := context.Background()
	for _, deleteMemory := range []bool{false, true} {
		s, st, api := newService(t)
		b := create(t, s, "alpha")
		got, _ := st.GetBot(ctx, b.ID)
		sess, _ := api.CreateSession(ctx, agent.CreateSessionInput{Agent: agent.AgentRef{ID: got.AgentID}, EnvironmentID: got.EnvironmentID})
		if _, err := st.Bot(b.ID).CreateThread(ctx, store.ThreadKey{TeamID: "T", ChannelID: "C", RootTS: "1.1"}, sess.ID, "U1"); err != nil {
			t.Fatal(err)
		}

		if err := s.Delete(ctx, b.ID, deleteMemory); err != nil {
			t.Fatal(err)
		}
		if s, _ := api.GetSession(ctx, sess.ID); s.Status != agent.StatusArchived {
			t.Errorf("session %s", s.Status)
		}
		if !api.AgentArchived(got.AgentID) || !api.EnvironmentArchived(got.EnvironmentID) {
			t.Error("agent or environment not archived")
		}
		_, archived, exists := api.MemoryStore(got.MemoryStoreID)
		if deleteMemory && exists {
			t.Error("memory store not deleted")
		}
		if !deleteMemory && (!exists || !archived) {
			t.Error("memory store not archived and kept")
		}
		if _, err := st.GetBot(ctx, b.ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("bot still there: %v", err)
		}
	}
}

func TestSplitPrompt(t *testing.T) {
	fixed, ja := FixedPart(FixedVersion, "en"), FixedPart(FixedVersion, "ja")
	for _, tt := range []struct {
		system, bot string
		version     int
		lang        string
	}{
		{"Be nice.\n\n" + fixed, "Be nice.", FixedVersion, "en"},
		{fixed, "", FixedVersion, "en"},
		{"  Be nice.\n\n" + fixed + "\n", "Be nice.", FixedVersion, "en"},
		{"Be nice.", "Be nice.", 0, ""},
		{fixed + "\n\nextra", fixed + "\n\nextra", 0, ""},
		{"丁寧に。\n\n" + ja, "丁寧に。", FixedVersion, "ja"},
		{ja, "", FixedVersion, "ja"},
	} {
		bot, v, lang, _ := splitPrompt(tt.system)
		if bot != tt.bot || v != tt.version || lang != tt.lang {
			t.Errorf("splitPrompt(%.20q) = %.20q, %d, %q; want %.20q, %d, %q", tt.system, bot, v, lang, tt.bot, tt.version, tt.lang)
		}
	}
	if composePrompt("", "en", store.GCPSettings{}) != fixed || composePrompt("", "ja", store.GCPSettings{}) != ja {
		t.Error("composePrompt with an empty bot part isn't the fixed part alone")
	}
}

// Every fixed part version ships in every language, and every language has
// a default prompt.
func TestPromptsInEveryLanguage(t *testing.T) {
	for _, lang := range Languages {
		if n := len(fixedParts[lang]); n != FixedVersion {
			t.Errorf("%s has %d fixed parts, want %d", lang, n, FixedVersion)
		}
		if DefaultPrompt(lang) == "" {
			t.Errorf("%s has no default prompt", lang)
		}
		// The tags and attributes are what sibot sends; they aren't translated.
		for _, word := range []string{"<slack_message>", "<slack_link>", "`context`", "`linked`", `context="true"`, `from_you="true"`,
			"`channel_id`", "`ts`", `thread="true"`, `omitted="N"`, `linked="true"`, "`sibot:`"} {
			if !strings.Contains(FixedPart(FixedVersion, lang), word) {
				t.Errorf("%s fixed part lacks %s", lang, word)
			}
		}
	}
}

// The language is the bot's: it picks the fixed part on create and on
// every save, and changing it makes a new version.
func TestPromptLanguage(t *testing.T) {
	ctx := context.Background()
	s, st, api := newService(t)
	nb, _ := s.Defaults(ctx, "ja")
	nb.Name = "nihongo"
	b, err := s.Create(ctx, nb)
	if err != nil {
		t.Fatal(err)
	}
	def, _, _ := api.Agent(b.AgentID)
	if def.System != DefaultPrompt("ja")+"\n\n"+FixedPart(FixedVersion, "ja") {
		t.Errorf("system prompt:\n%s", def.System)
	}
	state, _ := s.Agent(ctx, b.ID)
	if state.Language != "ja" || state.Fixed != FixedPart(FixedVersion, "ja") || state.FixedOutdated || state.Versions[0].FixedLanguage != "ja" {
		t.Errorf("state = %+v", state)
	}
	recs, _ := st.ListAgentVersions(ctx, b.ID)
	if recs[1].FixedLanguage != "ja" {
		t.Errorf("recorded version = %+v", recs[1])
	}

	// A save that names no language keeps the bot's.
	if _, err := s.SaveAgent(ctx, b.ID, AgentEdit{Model: "m", Prompt: "短く。"}, 1); err != nil {
		t.Fatal(err)
	}
	if def, _, _ := api.Agent(b.AgentID); !strings.HasSuffix(def.System, FixedPart(FixedVersion, "ja")) {
		t.Errorf("save without a language changed it:\n%s", def.System)
	}
	// Changing only the language makes a version.
	v, err := s.SaveAgent(ctx, b.ID, AgentEdit{Model: "m", Prompt: "短く。", Language: "en"}, 2)
	if err != nil || v != 3 {
		t.Fatalf("language change = %d, %v", v, err)
	}
	if got, _ := st.GetBot(ctx, b.ID); got.PromptLanguage != "en" {
		t.Errorf("language = %q", got.PromptLanguage)
	}
	state, _ = s.Agent(ctx, b.ID)
	if state.FixedOutdated || state.Versions[0].FixedLanguage != "en" || state.Versions[0].Prompt != "短く。" {
		t.Errorf("after the change: %+v", state.Versions[0])
	}
	// The setting changed elsewhere: the newest version is in the other
	// language, which the next save fixes.
	if err := st.SetPromptLanguage(ctx, b.ID, "ja"); err != nil {
		t.Fatal(err)
	}
	if state, _ := s.Agent(ctx, b.ID); !state.FixedOutdated {
		t.Error("a version in another language isn't outdated")
	}

	if _, err := s.SaveAgent(ctx, b.ID, AgentEdit{Model: "m", Language: "fr"}, 3); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown language: err = %v", err)
	}
	nb.Name, nb.Language = "other", "fr"
	if _, err := s.Create(ctx, nb); !errors.Is(err, ErrInvalid) {
		t.Errorf("create with an unknown language: err = %v", err)
	}
}
