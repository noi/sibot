package storetest

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/noi/sibot/internal/store"
)

func testBotLifecycle(t *testing.T, open Open) {
	ctx := context.Background()
	s, c := openStore(t, open)

	if _, err := s.CreateBot(ctx, store.Bot{ID: "short", Name: "x"}); err == nil {
		t.Error("CreateBot with a bad ID: no error")
	}
	if _, err := s.CreateBot(ctx, store.Bot{ID: store.NewBotID()}); err == nil {
		t.Error("CreateBot without a name: no error")
	}
	a, err := s.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: "alpha", Description: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if !a.CreatedAt.Equal(t0) || !a.UpdatedAt.Equal(t0) || a.PromptLanguage != "en" {
		t.Errorf("created bot = %+v", a)
	}
	if got, err := s.GetBot(ctx, a.ID); err != nil || got.Name != "alpha" || got.Description != "first" || !got.CreatedAt.Equal(t0) || got.Enabled {
		t.Errorf("GetBot = %+v, %v", got, err)
	}
	if _, err := s.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: "alpha"}); !errors.Is(err, store.ErrNameTaken) {
		t.Errorf("duplicate name: err = %v, want ErrNameTaken", err)
	}
	c.advance(time.Second)
	b, err := s.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: "beta", PromptLanguage: "ja"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetBot(ctx, b.ID); got.PromptLanguage != "ja" {
		t.Errorf("prompt language = %q, want ja", got.PromptLanguage)
	}

	c.advance(time.Second)
	a.Enabled, a.ThreadIdleArchive, a.Description = true, 30*time.Minute, "renamed"
	if err := s.UpdateBot(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetBot(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.ThreadIdleArchive != 30*time.Minute || got.Description != "renamed" || !got.UpdatedAt.Equal(c.now()) || !got.CreatedAt.Equal(t0) {
		t.Errorf("after update: %+v", got)
	}
	a.ThreadIdleArchive = 0
	if err := s.UpdateBot(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetBot(ctx, a.ID); got.ThreadIdleArchive != 0 {
		t.Errorf("idle archive back to the default: %v", got.ThreadIdleArchive)
	}
	b.Name = "alpha"
	if err := s.UpdateBot(ctx, b); !errors.Is(err, store.ErrNameTaken) {
		t.Errorf("rename onto a taken name: err = %v, want ErrNameTaken", err)
	}
	if got, _ := s.GetBot(ctx, b.ID); got.Name != "beta" {
		t.Errorf("a refused rename changed the name to %q", got.Name)
	}
	b.Name = "beta"
	if err := s.UpdateBot(ctx, b); err != nil {
		t.Errorf("keeping its own name: %v", err)
	}
	if err := s.UpdateBot(ctx, store.Bot{ID: store.NewBotID(), Name: "gamma"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("update a missing bot: err = %v, want ErrNotFound", err)
	}

	bots, err := s.ListBots(ctx)
	if err != nil || len(bots) != 2 || bots[0].ID != a.ID || bots[1].ID != b.ID {
		t.Errorf("ListBots = %+v, %v; want alpha, beta", bots, err)
	}

	if err := s.DeleteBot(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetBot(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetBot after delete: err = %v, want ErrNotFound", err)
	}
	if err := s.DeleteBot(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("delete twice: err = %v, want ErrNotFound", err)
	}
	if err := s.UpdateBot(ctx, a); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("update a deleted bot: err = %v, want ErrNotFound", err)
	}
	bots, err = s.ListBots(ctx)
	if err != nil || len(bots) != 1 || bots[0].ID != b.ID {
		t.Errorf("ListBots = %+v, %v; want only beta", bots, err)
	}
	// A deleted bot's name is free again.
	if _, err := s.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: "alpha"}); err != nil {
		t.Errorf("reuse a deleted bot's name: %v", err)
	}
	// Its ID isn't.
	if _, err := s.CreateBot(ctx, store.Bot{ID: a.ID, Name: "delta"}); err == nil {
		t.Error("reuse a deleted bot's ID: no error")
	}
}

func testBotResources(t *testing.T, open Open) {
	ctx := context.Background()
	s, _ := openStore(t, open)
	a := createBot(t, s, "alpha")
	if a.Memory.Access != "read_write" || a.Memory.Enabled {
		t.Errorf("new bot's memory = %+v", a.Memory)
	}

	if err := s.SaveResources(ctx, a.ID, "", "env_1", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveResources(ctx, a.ID, "agent_1", "", "memstore_1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPinnedVersion(ctx, a.ID, 3); err != nil {
		t.Fatal(err)
	}
	m := store.MemorySettings{Enabled: true, Access: "read_only", Instructions: "notes"}
	if err := s.SetMemory(ctx, a.ID, m); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPromptLanguage(ctx, a.ID, "ja"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetBot(ctx, a.ID)
	if got.AgentID != "agent_1" || got.EnvironmentID != "env_1" || got.MemoryStoreID != "memstore_1" || got.PinnedVersion != 3 || got.Memory != m || got.PromptLanguage != "ja" {
		t.Errorf("bot = %+v", got)
	}
	// UpdateBot leaves them alone.
	got.Name = "renamed"
	got.AgentID, got.PinnedVersion, got.PromptLanguage = "other", 9, "en"
	if err := s.UpdateBot(ctx, got); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.GetBot(ctx, a.ID); again.AgentID != "agent_1" || again.PinnedVersion != 3 || again.PromptLanguage != "ja" || again.Name != "renamed" {
		t.Errorf("after UpdateBot: %+v", again)
	}
	if err := s.SetPinnedVersion(ctx, a.ID, 0); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.GetBot(ctx, a.ID); again.PinnedVersion != 0 {
		t.Errorf("unpinned: %d", again.PinnedVersion)
	}
	if err := s.SetPinnedVersion(ctx, a.ID, -1); err == nil {
		t.Error("negative version: no error")
	}
	if err := s.SetMemory(ctx, a.ID, store.MemorySettings{Access: "write"}); err == nil {
		t.Error("bad access: no error")
	}
	if err := s.SetPromptLanguage(ctx, a.ID, ""); err == nil {
		t.Error("empty language: no error")
	}

	missing := store.NewBotID()
	for name, err := range map[string]error{
		"SaveResources":     s.SaveResources(ctx, missing, "a", "", ""),
		"SetPinnedVersion":  s.SetPinnedVersion(ctx, missing, 1),
		"SetMemory":         s.SetMemory(ctx, missing, m),
		"SetPromptLanguage": s.SetPromptLanguage(ctx, missing, "en"),
	} {
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s on a missing bot: err = %v, want ErrNotFound", name, err)
		}
	}
}

func testAgentVersions(t *testing.T, open Open) {
	ctx := context.Background()
	s, c := openStore(t, open)
	a := createBot(t, s, "alpha")
	if vs, err := s.ListAgentVersions(ctx, a.ID); err != nil || len(vs) != 0 {
		t.Errorf("no versions yet: %+v, %v", vs, err)
	}
	if err := s.RecordAgentVersion(ctx, a.ID, store.AgentVersion{Version: 1, Summary: "created", FixedVersion: 1}); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	if err := s.RecordAgentVersion(ctx, a.ID, store.AgentVersion{Version: 2, Summary: "edited", FixedVersion: 1, FixedLanguage: "ja"}); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	// Recording a version again replaces it but keeps when it was made.
	if err := s.RecordAgentVersion(ctx, a.ID, store.AgentVersion{Version: 1, Summary: "created again", FixedVersion: 2}); err != nil {
		t.Fatal(err)
	}
	vs, err := s.ListAgentVersions(ctx, a.ID)
	want := map[int]store.AgentVersion{
		1: {Version: 1, Summary: "created again", FixedVersion: 2, FixedLanguage: "en", CreatedAt: t0},
		2: {Version: 2, Summary: "edited", FixedVersion: 1, FixedLanguage: "ja", CreatedAt: t0.Add(time.Minute)},
	}
	if err != nil || len(vs) != len(want) {
		t.Fatalf("ListAgentVersions = %+v, %v", vs, err)
	}
	for v, w := range want {
		g := vs[v]
		if g.Version != w.Version || g.Summary != w.Summary || g.FixedVersion != w.FixedVersion || g.FixedLanguage != w.FixedLanguage || !g.CreatedAt.Equal(w.CreatedAt) {
			t.Errorf("version %d = %+v, want %+v", v, g, w)
		}
	}
	b := createBot(t, s, "beta")
	if vs, _ := s.ListAgentVersions(ctx, b.ID); len(vs) != 0 {
		t.Errorf("another bot's versions: %+v", vs)
	}
}

func testSlackTokens(t *testing.T, open Open) {
	ctx := context.Background()
	c := &clock{t: t0}
	k := newKey(t)
	s := open(t, Options{Now: c.now, Key: k})
	a := createBot(t, s, "alpha")
	b := createBot(t, s, "beta")

	if _, err := s.GetSlackApp(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetSlackApp before save: err = %v", err)
	}
	if _, err := s.GetSlackTokens(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetSlackTokens before save: err = %v", err)
	}
	app := store.SlackApp{TeamID: "T1", TeamName: "Sandbox", TeamDomain: "sandbox", BotUserID: "U1", BotUserName: "alpha", AppID: "A1"}
	tok := store.SlackTokens{BotToken: "xoxb-secret-bot", AppToken: "xapp-secret-app"}
	if err := s.SaveSlack(ctx, a.ID, store.SlackApp{TeamID: "T1"}, tok); err == nil {
		t.Error("SaveSlack without an app ID: no error")
	}
	if err := s.SaveSlack(ctx, a.ID, app, store.SlackTokens{BotToken: "xoxb-1"}); err == nil {
		t.Error("SaveSlack with neither an app token nor a signing secret: no error")
	}
	if err := s.SaveSlack(ctx, a.ID, app, store.SlackTokens{AppToken: "xapp-1", SigningSecret: "s"}); err == nil {
		t.Error("SaveSlack without a bot token: no error")
	}
	if err := s.SaveSlack(ctx, store.NewBotID(), app, tok); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SaveSlack on a missing bot: err = %v, want ErrNotFound", err)
	}
	if err := s.SaveSlack(ctx, a.ID, app, tok); err != nil {
		t.Fatal(err)
	}
	gotApp, err := s.GetSlackApp(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !gotApp.UpdatedAt.Equal(t0) || !gotApp.AppTokenSet || gotApp.SigningSecretSet {
		t.Errorf("UpdatedAt = %v, AppTokenSet %v, SigningSecretSet %v; want %v, true, false", gotApp.UpdatedAt, gotApp.AppTokenSet, gotApp.SigningSecretSet, t0)
	}
	gotApp.UpdatedAt, gotApp.AppTokenSet = time.Time{}, false
	if gotApp != app {
		t.Errorf("GetSlackApp = %+v, want %+v", gotApp, app)
	}
	if got, err := s.GetSlackTokens(ctx, a.ID); err != nil || got != tok {
		t.Errorf("GetSlackTokens = %+v, %v", got, err)
	}

	if err := s.SaveSlack(ctx, b.ID, app, tok); !errors.Is(err, store.ErrSlackAppTaken) {
		t.Errorf("same app on another bot: err = %v, want ErrSlackAppTaken", err)
	}
	if _, err := s.GetSlackApp(ctx, b.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused SaveSlack saved the app: err = %v", err)
	}
	// The same bot can save its app again, with new tokens.
	c.advance(time.Minute)
	tok2 := store.SlackTokens{BotToken: "xoxb-new", AppToken: "xapp-new"}
	if err := s.SaveSlack(ctx, a.ID, app, tok2); err != nil {
		t.Fatalf("replace tokens: %v", err)
	}
	if got, _ := s.GetSlackTokens(ctx, a.ID); got != tok2 {
		t.Errorf("after replacing: %+v", got)
	}
	if got, _ := s.GetSlackApp(ctx, a.ID); !got.UpdatedAt.Equal(c.now()) {
		t.Errorf("UpdatedAt after replacing = %v", got.UpdatedAt)
	}
	// A signing secret alone (the Events API) is enough, and replaces
	// the app token with none.
	tok3 := store.SlackTokens{BotToken: "xoxb-3", SigningSecret: "8f742231b10e8888abcd99yyyzzz85a5"}
	if err := s.SaveSlack(ctx, a.ID, app, tok3); err != nil {
		t.Fatalf("save with a signing secret: %v", err)
	}
	if got, err := s.GetSlackTokens(ctx, a.ID); err != nil || got != tok3 {
		t.Errorf("GetSlackTokens = %+v, %v; want %+v", got, err, tok3)
	}
	if got, _ := s.GetSlackApp(ctx, a.ID); got.AppTokenSet || !got.SigningSecretSet {
		t.Errorf("after saving a signing secret alone: AppTokenSet %v, SigningSecretSet %v", got.AppTokenSet, got.SigningSecretSet)
	}
	tok4 := store.SlackTokens{BotToken: "xoxb-4", AppToken: "xapp-4", SigningSecret: "secret4"}
	if err := s.SaveSlack(ctx, a.ID, app, tok4); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSlackTokens(ctx, a.ID); got != tok4 {
		t.Errorf("GetSlackTokens = %+v, want %+v", got, tok4)
	}

	noKey := open(t, Options{Now: c.now})
	if _, err := noKey.GetSlackTokens(ctx, a.ID); !errors.Is(err, store.ErrNoKey) {
		t.Errorf("no key: err = %v, want ErrNoKey", err)
	}
	if err := noKey.SaveSlack(ctx, a.ID, app, tok); !errors.Is(err, store.ErrNoKey) {
		t.Errorf("save without key: err = %v, want ErrNoKey", err)
	}
	// What isn't secret reads without the key.
	if _, err := noKey.GetSlackApp(ctx, a.ID); err != nil {
		t.Errorf("GetSlackApp without key: %v", err)
	}
}

func testSlackTokensWrongKey(t *testing.T, open Open) {
	ctx := context.Background()
	s, _ := openStore(t, open)
	a := createBot(t, s, "alpha")
	if err := s.SaveSlack(ctx, a.ID, store.SlackApp{AppID: "A1"}, store.SlackTokens{BotToken: "xoxb-1", AppToken: "xapp-1"}); err != nil {
		t.Fatal(err)
	}
	other := open(t, Options{Key: newKey(t)})
	if _, err := other.GetSlackTokens(ctx, a.ID); err == nil {
		t.Error("tokens opened with another key")
	}
}

func testDeleteBotForgets(t *testing.T, open Open) {
	ctx := context.Background()
	s, _ := openStore(t, open)
	a := createBot(t, s, "alpha")
	app := store.SlackApp{AppID: "A1", TeamID: "T1"}
	tok := store.SlackTokens{BotToken: "xoxb-1", AppToken: "xapp-1"}
	if err := s.SaveSlack(ctx, a.ID, app, tok); err != nil {
		t.Fatal(err)
	}
	if err := s.SetChannels(ctx, a.ID, store.ScopeListed, []store.Channel{{ID: "C1"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUsers(ctx, a.ID, store.ScopeListed, []store.User{{ID: "U1"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveGitHubApp(ctx, store.GitHubApp{AppID: 1, Slug: "s"}, []byte("k")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRepositories(ctx, a.ID, []store.Repository{{ID: "r1", FullName: "acme/web", InstallationID: 1, Permission: "read"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAgentVersion(ctx, a.ID, store.AgentVersion{Version: 1, FixedVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Bot(a.ID).CreateThread(ctx, key("1.1"), "sess_1", "U1"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateBot(ctx, store.Bot{ID: a.ID, Name: a.Name, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteBot(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSlackTokens(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("tokens after delete: err = %v, want ErrNotFound", err)
	}
	if _, err := s.GetSlackApp(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("app after delete: err = %v, want ErrNotFound", err)
	}
	if chs, _ := s.ListChannels(ctx, a.ID); len(chs) != 0 {
		t.Errorf("channels after delete: %+v", chs)
	}
	if us, _ := s.ListUsers(ctx, a.ID); len(us) != 0 {
		t.Errorf("users after delete: %+v", us)
	}
	if rs, _ := s.ListRepositories(ctx, a.ID); len(rs) != 0 {
		t.Errorf("repositories after delete: %+v", rs)
	}
	// What it did stays.
	if ts, _ := s.ListThreads(ctx, a.ID, 10); len(ts) != 1 {
		t.Errorf("threads after delete: %+v", ts)
	}
	if vs, _ := s.ListAgentVersions(ctx, a.ID); len(vs) != 1 {
		t.Errorf("agent versions after delete: %+v", vs)
	}
	// The app is free for another bot.
	b := createBot(t, s, "beta")
	if err := s.SaveSlack(ctx, b.ID, app, tok); err != nil {
		t.Errorf("reuse a deleted bot's app: %v", err)
	}
}

func testChannelsAndUsers(t *testing.T, open Open) {
	ctx := context.Background()
	s, _ := openStore(t, open)
	a := createBot(t, s, "alpha")
	if a.ChannelScope != store.ScopeListed || a.UserScope != store.ScopeAll {
		t.Errorf("new bot scopes: channels %q, users %q; want listed, all", a.ChannelScope, a.UserScope)
	}
	if got, _ := s.GetBot(ctx, a.ID); got.ChannelScope != store.ScopeListed || got.UserScope != store.ScopeAll {
		t.Errorf("stored scopes: channels %q, users %q; want listed, all", got.ChannelScope, got.UserScope)
	}
	if got, err := s.ListChannels(ctx, a.ID); err != nil || len(got) != 0 {
		t.Errorf("no channels yet: %+v, %v", got, err)
	}

	chs := []store.Channel{{ID: "C2", Name: "random"}, {ID: "C1", Name: "general"}}
	if err := s.SetChannels(ctx, a.ID, store.ScopeListed, chs); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListChannels(ctx, a.ID)
	if want := []store.Channel{{ID: "C1", Name: "general"}, {ID: "C2", Name: "random"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ListChannels = %+v, %v; want %+v", got, err, want)
	}
	if err := s.SetChannels(ctx, a.ID, store.ScopeListed, []store.Channel{{ID: "C1"}, {ID: "C1"}}); err == nil {
		t.Error("duplicate channel: no error")
	}
	if err := s.SetChannels(ctx, a.ID, store.ScopeAll, []store.Channel{{ID: "C3"}, {ID: ""}}); err == nil {
		t.Error("empty channel ID: no error")
	}
	if got, _ := s.ListChannels(ctx, a.ID); len(got) != 2 {
		t.Errorf("a failed SetChannels changed the list: %+v", got)
	}
	if got, _ := s.GetBot(ctx, a.ID); got.ChannelScope != store.ScopeListed {
		t.Errorf("a failed SetChannels changed the scope: %q", got.ChannelScope)
	}
	if err := s.SetChannels(ctx, a.ID, store.ScopeAll, chs[:1]); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetBot(ctx, a.ID); got.ChannelScope != store.ScopeAll {
		t.Errorf("channel scope = %q, want all", got.ChannelScope)
	}
	if got, _ := s.ListChannels(ctx, a.ID); len(got) != 1 {
		t.Errorf("the list under ScopeAll: %+v, want it kept", got)
	}
	if err := s.SetChannels(ctx, a.ID, "everywhere", nil); err == nil {
		t.Error("unknown scope: no error")
	}
	if err := s.SetChannels(ctx, a.ID, store.ScopeListed, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListChannels(ctx, a.ID); len(got) != 0 {
		t.Errorf("after clearing: %+v", got)
	}

	if err := s.SetUsers(ctx, a.ID, store.ScopeListed, []store.User{{ID: "U2", Name: "bob"}, {ID: "U1", Name: "alice"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListUsers(ctx, a.ID); !reflect.DeepEqual(got, []store.User{{ID: "U1", Name: "alice"}, {ID: "U2", Name: "bob"}}) {
		t.Errorf("ListUsers = %+v", got)
	}
	if got, _ := s.GetBot(ctx, a.ID); got.UserScope != store.ScopeListed {
		t.Errorf("user scope = %q, want listed", got.UserScope)
	}
	if err := s.SetUsers(ctx, a.ID, store.ScopeListed, []store.User{{ID: "U1"}, {ID: "U1"}}); err == nil {
		t.Error("duplicate user: no error")
	}
	if err := s.SetUsers(ctx, store.NewBotID(), store.ScopeAll, nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SetUsers on a missing bot: err = %v, want ErrNotFound", err)
	}
	if err := s.SetChannels(ctx, store.NewBotID(), store.ScopeAll, nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SetChannels on a missing bot: err = %v, want ErrNotFound", err)
	}
	// Another bot's lists are its own.
	b := createBot(t, s, "beta")
	if got, _ := s.ListUsers(ctx, b.ID); len(got) != 0 {
		t.Errorf("beta's users: %+v", got)
	}
}

func testSettings(t *testing.T, open Open) {
	ctx := context.Background()
	s, _ := openStore(t, open)
	got, err := s.GetSettings(ctx)
	if want := store.DefaultSettings(); err != nil || got != want {
		t.Errorf("defaults = %+v, %v", got, err)
	}
	want := store.Settings{ThreadIdleArchive: 2 * time.Hour, DefaultModel: "claude-sonnet-5-5"}
	if err := s.SaveSettings(ctx, want); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSettings(ctx); got != want {
		t.Errorf("after save: %+v, want %+v", got, want)
	}
	if err := s.SaveSettings(ctx, store.Settings{ThreadIdleArchive: 30 * time.Second, DefaultModel: "m"}); err == nil {
		t.Error("idle archive under a minute: no error")
	}
	if err := s.SaveSettings(ctx, store.Settings{ThreadIdleArchive: time.Hour}); err == nil {
		t.Error("empty model: no error")
	}
	if got, _ := s.GetSettings(ctx); got != want {
		t.Errorf("after refused saves: %+v, want %+v", got, want)
	}
}

// testSharedData checks that two Stores on one backend see each other's
// writes, as two processes on one database do.
func testSharedData(t *testing.T, open Open) {
	ctx := context.Background()
	k := newKey(t)
	a := open(t, Options{Key: k})
	b := open(t, Options{Key: k})
	bot := createBot(t, a, "alpha")
	if err := a.SaveSlack(ctx, bot.ID, store.SlackApp{AppID: "A1"}, store.SlackTokens{BotToken: "xoxb-1", AppToken: "xapp-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Bot(bot.ID).CreateThread(ctx, key("1.1"), "sess_1", "U1"); err != nil {
		t.Fatal(err)
	}
	if got, err := b.GetBot(ctx, bot.ID); err != nil || got.Name != "alpha" {
		t.Errorf("GetBot from the other store = %+v, %v", got, err)
	}
	if tok, err := b.GetSlackTokens(ctx, bot.ID); err != nil || tok.BotToken != "xoxb-1" {
		t.Errorf("GetSlackTokens from the other store = %+v, %v", tok, err)
	}
	if th, err := b.FindThread(ctx, "sess_1"); err != nil || th.BotID != bot.ID {
		t.Errorf("FindThread from the other store = %+v, %v", th, err)
	}
	if _, err := b.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: "alpha"}); !errors.Is(err, store.ErrNameTaken) {
		t.Errorf("name taken through the other store: err = %v", err)
	}
}
