package store

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/noi/sibot/internal/secret"
)

func openWithKey(t *testing.T) (*Store, string) {
	t.Helper()
	k, err := secret.Parse(secret.Generate())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sibot.db")
	c := &clock{t: t0}
	s, err := Open(context.Background(), Config{Path: path, Now: c.now, Key: k})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

func TestNewBotID(t *testing.T) {
	a, b := NewBotID(), NewBotID()
	if !validBotID(a) || a == b {
		t.Errorf("NewBotID = %q, %q", a, b)
	}
	if a[12] != '4' {
		t.Errorf("%q is not a version 4 UUID", a)
	}
}

func TestBotLifecycle(t *testing.T) {
	ctx := context.Background()
	s, _ := openWithKey(t)

	if _, err := s.CreateBot(ctx, Bot{ID: "short", Name: "x"}); err == nil {
		t.Error("CreateBot with a bad ID: no error")
	}
	a, err := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "alpha", Description: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "alpha"}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("duplicate name: err = %v, want ErrNameTaken", err)
	}
	b, err := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "beta"})
	if err != nil {
		t.Fatal(err)
	}

	a.Enabled, a.ThreadIdleArchive, a.Description = true, 30*time.Minute, "renamed"
	if err := s.UpdateBot(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetBot(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.ThreadIdleArchive != 30*time.Minute || got.Description != "renamed" {
		t.Errorf("after update: %+v", got)
	}
	b.Name = "alpha"
	if err := s.UpdateBot(ctx, b); !errors.Is(err, ErrNameTaken) {
		t.Errorf("rename onto a taken name: err = %v, want ErrNameTaken", err)
	}

	if err := s.DeleteBot(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetBot(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetBot after delete: err = %v, want ErrNotFound", err)
	}
	if err := s.DeleteBot(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: err = %v, want ErrNotFound", err)
	}
	bots, err := s.ListBots(ctx)
	if err != nil || len(bots) != 1 || bots[0].ID != b.ID {
		t.Errorf("ListBots = %+v, %v; want only beta", bots, err)
	}
	// A deleted bot's name is free again.
	if _, err := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "alpha"}); err != nil {
		t.Errorf("reuse a deleted bot's name: %v", err)
	}
}

func TestSlackTokensSealed(t *testing.T) {
	ctx := context.Background()
	s, path := openWithKey(t)
	a, _ := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "alpha"})
	b, _ := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "beta"})

	if _, err := s.GetSlackApp(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetSlackApp before save: err = %v", err)
	}
	app := SlackApp{TeamID: "T1", TeamName: "Sandbox", TeamDomain: "sandbox", BotUserID: "U1", BotUserName: "alpha", AppID: "A1"}
	tok := SlackTokens{BotToken: "xoxb-secret-bot", AppToken: "xapp-secret-app"}
	if err := s.SaveSlack(ctx, a.ID, app, tok); err != nil {
		t.Fatal(err)
	}
	gotApp, err := s.GetSlackApp(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	gotApp.UpdatedAt = time.Time{}
	if gotApp != app {
		t.Errorf("GetSlackApp = %+v, want %+v", gotApp, app)
	}
	if got, err := s.GetSlackTokens(ctx, a.ID); err != nil || got != tok {
		t.Errorf("GetSlackTokens = %+v, %v", got, err)
	}

	if err := s.SaveSlack(ctx, b.ID, app, tok); !errors.Is(err, ErrSlackAppTaken) {
		t.Errorf("same app on another bot: err = %v, want ErrSlackAppTaken", err)
	}

	// Nothing in the file reads as a token.
	_ = s.Close()
	raw := openRaw(t, path)
	var botTok, appTok []byte
	if err := raw.QueryRow(`SELECT bot_token, app_token FROM bot_slack`).Scan(&botTok, &appTok); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(botTok, []byte("xoxb")) || bytes.Contains(appTok, []byte("xapp")) {
		t.Error("token stored in the clear")
	}
	// Swapping the two sealed values doesn't hand one out as the other.
	if _, err := raw.Exec(`UPDATE bot_slack SET bot_token = app_token, app_token = bot_token`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	s2, err := Open(ctx, Config{Path: path, Key: s.key})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	if _, err := s2.GetSlackTokens(ctx, a.ID); !errors.Is(err, secret.ErrCorrupt) {
		t.Errorf("swapped tokens: err = %v, want secret.ErrCorrupt", err)
	}

	noKey, err := Open(ctx, Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = noKey.Close() }()
	if _, err := noKey.GetSlackTokens(ctx, a.ID); !errors.Is(err, ErrNoKey) {
		t.Errorf("no key: err = %v, want ErrNoKey", err)
	}
	if err := noKey.SaveSlack(ctx, a.ID, app, tok); !errors.Is(err, ErrNoKey) {
		t.Errorf("save without key: err = %v, want ErrNoKey", err)
	}
}

func TestDeleteBotForgetsTokens(t *testing.T) {
	ctx := context.Background()
	s, _ := openWithKey(t)
	a, _ := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "alpha"})
	app := SlackApp{AppID: "A1", TeamID: "T1"}
	if err := s.SaveSlack(ctx, a.ID, app, SlackTokens{BotToken: "xoxb-1", AppToken: "xapp-1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetChannels(ctx, a.ID, ScopeListed, []Channel{{ID: "C1"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBot(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSlackTokens(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("tokens after delete: err = %v, want ErrNotFound", err)
	}
	if chs, _ := s.ListChannels(ctx, a.ID); len(chs) != 0 {
		t.Errorf("channels after delete: %+v", chs)
	}
	// The app is free for another bot.
	b, _ := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "beta"})
	if err := s.SaveSlack(ctx, b.ID, app, SlackTokens{BotToken: "xoxb-1", AppToken: "xapp-1"}); err != nil {
		t.Errorf("reuse a deleted bot's app: %v", err)
	}
}

func TestChannelsAndUsers(t *testing.T) {
	ctx := context.Background()
	s, _ := openWithKey(t)
	a, _ := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "alpha"})
	if a.ChannelScope != ScopeListed || a.UserScope != ScopeAll {
		t.Errorf("new bot scopes: channels %q, users %q; want listed, all", a.ChannelScope, a.UserScope)
	}
	if got, _ := s.GetBot(ctx, a.ID); got.ChannelScope != ScopeListed || got.UserScope != ScopeAll {
		t.Errorf("stored scopes: channels %q, users %q; want listed, all", got.ChannelScope, got.UserScope)
	}

	chs := []Channel{{ID: "C2", Name: "random"}, {ID: "C1", Name: "general"}}
	if err := s.SetChannels(ctx, a.ID, ScopeListed, chs); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListChannels(ctx, a.ID)
	if want := []Channel{{ID: "C1", Name: "general"}, {ID: "C2", Name: "random"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ListChannels = %+v, %v; want %+v", got, err, want)
	}
	if err := s.SetChannels(ctx, a.ID, ScopeListed, []Channel{{ID: "C1"}, {ID: "C1"}}); err == nil {
		t.Error("duplicate channel: no error")
	}
	if got, _ := s.ListChannels(ctx, a.ID); len(got) != 2 {
		t.Errorf("a failed SetChannels changed the list: %+v", got)
	}
	if err := s.SetChannels(ctx, a.ID, ScopeAll, chs[:1]); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetBot(ctx, a.ID); got.ChannelScope != ScopeAll {
		t.Errorf("channel scope = %q, want all", got.ChannelScope)
	}
	if got, _ := s.ListChannels(ctx, a.ID); len(got) != 1 {
		t.Errorf("the list under ScopeAll: %+v, want it kept", got)
	}
	if err := s.SetChannels(ctx, a.ID, "everywhere", nil); err == nil {
		t.Error("unknown scope: no error")
	}
	if err := s.SetChannels(ctx, a.ID, ScopeListed, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListChannels(ctx, a.ID); len(got) != 0 {
		t.Errorf("after clearing: %+v", got)
	}

	if err := s.SetUsers(ctx, a.ID, ScopeListed, []User{{ID: "U1", Name: "alice"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListUsers(ctx, a.ID); !reflect.DeepEqual(got, []User{{ID: "U1", Name: "alice"}}) {
		t.Errorf("ListUsers = %+v", got)
	}
	if got, _ := s.GetBot(ctx, a.ID); got.UserScope != ScopeListed {
		t.Errorf("user scope = %q, want listed", got.UserScope)
	}
	if err := s.SetUsers(ctx, NewBotID(), ScopeAll, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetUsers on a missing bot: err = %v, want ErrNotFound", err)
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	s, _ := openWithKey(t)
	got, err := s.GetSettings(ctx)
	if want := (Settings{ThreadIdleArchive: DefaultThreadIdleArchive, DefaultModel: DefaultModel}); err != nil || got != want {
		t.Errorf("defaults = %+v, %v", got, err)
	}
	want := Settings{ThreadIdleArchive: 2 * time.Hour, DefaultModel: "claude-sonnet-5-5"}
	if err := s.SaveSettings(ctx, want); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSettings(ctx); got != want {
		t.Errorf("after save: %+v, want %+v", got, want)
	}
	if err := s.SaveSettings(ctx, Settings{ThreadIdleArchive: 30 * time.Second, DefaultModel: "m"}); err == nil {
		t.Error("idle archive under a minute: no error")
	}
}

func TestThreadsPerBot(t *testing.T) {
	ctx := context.Background()
	s, c := openFile(t)
	a, b := s.Bot(NewBotID()), s.Bot(NewBotID())
	k := key("1.1")

	if _, err := a.CreateThread(ctx, k, "sess_a", "U1"); err != nil {
		t.Fatal(err)
	}
	// Both bots mentioned in one thread: each has its own session.
	if _, err := b.CreateThread(ctx, k, "sess_b", "U1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.GetThread(ctx, k); got.SessionID != "sess_b" {
		t.Errorf("bot b's session = %q", got.SessionID)
	}
	c.advance(2 * time.Hour)
	if idle, _ := a.ListIdleThreads(ctx, time.Hour); len(idle) != 1 || idle[0].SessionID != "sess_a" {
		t.Errorf("bot a's idle threads = %+v", idle)
	}
	if err := a.MarkThreadArchived(ctx, k); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.GetThread(ctx, k); got.Archived() {
		t.Error("archiving bot a's thread archived bot b's")
	}

	if first, _ := a.MarkEventSeen(ctx, "Ev1"); !first {
		t.Error("bot a: Ev1 not first")
	}
	if first, _ := b.MarkEventSeen(ctx, "Ev1"); !first {
		t.Error("bot b: Ev1 seen by bot a counted as seen")
	}
}

func TestExclusive(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sibot.db")
	a, err := Open(ctx, Config{Path: path, Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, Config{Path: path, Exclusive: true}); !errors.Is(err, ErrLocked) {
		t.Errorf("second exclusive Open: err = %v, want ErrLocked", err)
	}
	// Tools that only read the database don't take the lock.
	shared, err := Open(ctx, Config{Path: path})
	if err != nil {
		t.Fatalf("non-exclusive Open beside an exclusive one: %v", err)
	}
	_ = shared.Close()
	_ = a.Close()
	b, err := Open(ctx, Config{Path: path, Exclusive: true})
	if err != nil {
		t.Fatalf("exclusive Open after the first closed: %v", err)
	}
	_ = b.Close()
}

func TestBotResources(t *testing.T) {
	ctx := context.Background()
	s, _ := openWithKey(t)
	a, _ := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "alpha"})
	if a.Memory.Access != "read_write" {
		t.Errorf("new bot's memory access = %q", a.Memory.Access)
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
	m := MemorySettings{Enabled: true, Access: "read_only", Instructions: "notes"}
	if err := s.SetMemory(ctx, a.ID, m); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetBot(ctx, a.ID)
	if got.AgentID != "agent_1" || got.EnvironmentID != "env_1" || got.MemoryStoreID != "memstore_1" || got.PinnedVersion != 3 || got.Memory != m {
		t.Errorf("bot = %+v", got)
	}
	// UpdateBot leaves them alone.
	got.Name = "renamed"
	if err := s.UpdateBot(ctx, got); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.GetBot(ctx, a.ID); again.AgentID != "agent_1" || again.PinnedVersion != 3 {
		t.Errorf("after UpdateBot: %+v", again)
	}
	if err := s.SetPinnedVersion(ctx, a.ID, 0); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.GetBot(ctx, a.ID); again.PinnedVersion != 0 {
		t.Errorf("unpinned: %d", again.PinnedVersion)
	}
	if err := s.SetMemory(ctx, a.ID, MemorySettings{Access: "write"}); err == nil {
		t.Error("bad access: no error")
	}

	if err := s.RecordAgentVersion(ctx, a.ID, AgentVersion{Version: 1, Summary: "created", FixedVersion: 1}); err != nil {
		t.Fatal(err)
	}
	vs, err := s.ListAgentVersions(ctx, a.ID)
	if err != nil || len(vs) != 1 || vs[1].Summary != "created" || vs[1].FixedVersion != 1 {
		t.Errorf("ListAgentVersions = %+v, %v", vs, err)
	}

	bs := s.Bot(a.ID)
	if _, err := bs.CreateThread(ctx, key("1.1"), "sess_1", "U1"); err != nil {
		t.Fatal(err)
	}
	if _, err := bs.CreateThread(ctx, key("1.2"), "sess_2", "U1"); err != nil {
		t.Fatal(err)
	}
	_ = bs.MarkThreadArchived(ctx, key("1.2"))
	active, err := bs.ListActiveThreads(ctx)
	if err != nil || len(active) != 1 || active[0].SessionID != "sess_1" {
		t.Errorf("ListActiveThreads = %+v, %v", active, err)
	}
}

func TestListAndFindThreads(t *testing.T) {
	ctx := context.Background()
	s, c := openFile(t)
	a, b := NewBotID(), NewBotID()
	if _, err := s.Bot(a).CreateThread(ctx, key("1.1"), "sess_a", "U1"); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	if _, err := s.Bot(b).CreateThread(ctx, key("1.1"), "sess_b", "U2"); err != nil {
		t.Fatal(err)
	}
	if err := s.Bot(a).FinishTurn(ctx, key("1.1")); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	if err := s.Bot(a).FinishTurn(ctx, key("1.1")); err != nil {
		t.Fatal(err)
	}

	all, err := s.ListThreads(ctx, "", 10)
	if err != nil || len(all) != 2 || all[0].BotID != a || all[0].Turns != 2 || all[1].StartedBy != "U2" {
		t.Errorf("ListThreads = %+v, %v; want bot a's (newest activity) first", all, err)
	}
	if one, _ := s.ListThreads(ctx, b, 10); len(one) != 1 || one[0].SessionID != "sess_b" {
		t.Errorf("ListThreads(b) = %+v", one)
	}
	if lim, _ := s.ListThreads(ctx, "", 1); len(lim) != 1 {
		t.Errorf("limit 1: %d threads", len(lim))
	}
	got, err := s.FindThread(ctx, "sess_b")
	if err != nil || got.BotID != b || got.Key != key("1.1") {
		t.Errorf("FindThread = %+v, %v", got, err)
	}
	if _, err := s.FindThread(ctx, "sess_x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("FindThread(missing): %v", err)
	}
	// A new session in the thread starts counting again.
	_ = s.Bot(a).MarkThreadArchived(ctx, key("1.1"))
	if th, _ := s.Bot(a).CreateThread(ctx, key("1.1"), "sess_a2", "U3"); th.Turns != 0 || th.StartedBy != "U3" {
		t.Errorf("renewed thread = %+v", th)
	}
}
