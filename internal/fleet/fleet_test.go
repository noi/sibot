package fleet

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/bot"
	"github.com/noi/sibot/internal/client/agent"
	agentfake "github.com/noi/sibot/internal/client/agent/fake"
	"github.com/noi/sibot/internal/client/chat"
	chatfake "github.com/noi/sibot/internal/client/chat/fake"
	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/sqlite"
)

type harness struct {
	t     *testing.T
	st    store.Store
	ag    *agentfake.Client
	fleet *Fleet

	mu    sync.Mutex
	chats map[string]*chatfake.Client // by bot token
	made  map[string]int
	fail  map[string]error
}

var spec = bot.SessionSpec{Agent: agent.AgentRef{ID: "agent_1", Version: 1}, EnvironmentID: "env_1"}

func newHarness(t *testing.T) *harness {
	t.Helper()
	key, err := secret.Parse(secret.Generate())
	if err != nil {
		t.Fatal(err)
	}
	st, err := sqlite.Open(context.Background(), sqlite.Config{Path: sqlite.Memory, Key: key, WatchInterval: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := &harness{t: t, st: st, ag: agentfake.New(), chats: map[string]*chatfake.Client{}, made: map[string]int{}, fail: map[string]error{}}
	h.fleet, err = New(Config{
		Store: st,
		Agent: h.ag,
		NewChat: func(tok store.SlackTokens) (chat.Client, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.made[tok.BotToken]++
			c := chatfake.New()
			if err := h.fail[tok.BotToken]; err != nil {
				c.FailRun(err)
			}
			h.chats[tok.BotToken] = c
			return c, nil
		},
		Sessions:   func(context.Context, string) (bot.SessionSpec, error) { return spec, nil },
		Logger:     slog.New(slog.DiscardHandler),
		MinBackoff: 10 * time.Millisecond,
		MaxBackoff: 20 * time.Millisecond,
		Bot:        func(c *bot.Config) { c.UpdateInterval = time.Millisecond },
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// addBot saves a bot whose bot token is "xoxb-<name>".
func (h *harness) addBot(name string, enabled bool, channels ...string) string {
	h.t.Helper()
	ctx := context.Background()
	b, err := h.st.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: name, Enabled: enabled})
	if err != nil {
		h.t.Fatal(err)
	}
	tok := store.SlackTokens{BotToken: "xoxb-" + name, AppToken: "xapp-" + name}
	if err := h.st.SaveSlack(ctx, b.ID, store.SlackApp{AppID: "A-" + name}, tok); err != nil {
		h.t.Fatal(err)
	}
	var chs []store.Channel
	for _, c := range channels {
		chs = append(chs, store.Channel{ID: c})
	}
	if err := h.st.SetChannels(ctx, b.ID, store.ScopeListed, chs); err != nil {
		h.t.Fatal(err)
	}
	return b.ID
}

func (h *harness) run() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.fleet.Run(ctx) }()
	h.t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				h.t.Errorf("Run: %v", err)
			}
		case <-time.After(5 * time.Second):
			h.t.Error("Run didn't return")
		}
	})
	h.waitFor("fleet running", func() bool {
		h.fleet.mu.Lock()
		defer h.fleet.mu.Unlock()
		return h.fleet.ctx != nil
	})
}

func (h *harness) waitFor(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (h *harness) waitState(id string, want State) {
	h.t.Helper()
	h.waitFor("state "+string(want), func() bool { return h.fleet.Status(id).State == want })
}

func (h *harness) chat(name string) *chatfake.Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.chats["xoxb-"+name]
}

func (h *harness) mention(name, channel, ts string) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := chat.Inbound{EventID: "Ev" + name + ts, TeamID: "T1", ChannelID: channel, TS: ts, UserID: "U1", Text: "<@UBOT> hi"}
	if err := h.chat(name).Deliver(ctx, m); err != nil {
		h.t.Fatal(err)
	}
}

func TestRunsEnabledBots(t *testing.T) {
	h := newHarness(t)
	a := h.addBot("alpha", true, "C1")
	b := h.addBot("beta", true, "C2")
	off := h.addBot("gamma", false, "C3")
	h.run()
	h.waitState(a, Running)
	h.waitState(b, Running)
	if got := h.fleet.Status(off).State; got != Stopped {
		t.Errorf("disabled bot is %s", got)
	}

	h.mention("alpha", "C1", "1.1")
	h.mention("beta", "C2", "1.1")
	// Beta isn't allowed in C1: it ignores the mention.
	h.mention("beta", "C1", "1.2")
	h.waitFor("two turns", func() bool { return len(h.ag.Turns()) == 2 })
	for _, turn := range h.ag.Turns() {
		s, _ := h.ag.GetSession(context.Background(), turn.Session)
		if s.Agent != spec.Agent || s.EnvironmentID != spec.EnvironmentID {
			t.Errorf("session %+v not created with the bot's spec", s)
		}
	}
	h.waitFor("replies", func() bool {
		return len(h.chat("alpha").Messages()) == 1 && len(h.chat("beta").Messages()) == 1
	})

	// Each bot keeps its own thread for the same channel/ts.
	if _, err := h.st.Bot(a).GetThread(context.Background(), store.ThreadKey{TeamID: "T1", ChannelID: "C1", RootTS: "1.1"}); err != nil {
		t.Errorf("alpha's thread: %v", err)
	}
	if _, err := h.st.Bot(b).GetThread(context.Background(), store.ThreadKey{TeamID: "T1", ChannelID: "C1", RootTS: "1.1"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("beta has alpha's thread: %v", err)
	}
}

// savedState is what the fleet last saved about the bot.
func (h *harness) savedState(id string) State {
	sts, err := h.st.ListBotStatus(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return sts[id].State
}

func (h *harness) waitSaved(id string, want State) {
	h.t.Helper()
	h.waitFor("saved state "+string(want), func() bool { return h.savedState(id) == want })
}

func (h *harness) connections(name string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.made["xoxb-"+name]
}

// The fleet follows what is saved: enabling, new tokens, new channels,
// disabling and deleting, each without being told.
func TestFollowsStore(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := h.addBot("alpha", false, "C1")
	h.run()
	b, err := h.st.GetBot(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	b.Enabled = true
	if err := h.st.UpdateBot(ctx, b); err != nil {
		t.Fatal(err)
	}
	h.waitState(id, Running)
	h.waitSaved(id, Running)

	time.Sleep(2 * time.Millisecond) // a new UpdatedAt
	if err := h.st.SaveSlack(ctx, id, store.SlackApp{AppID: "A-alpha"}, store.SlackTokens{BotToken: "xoxb-alpha", AppToken: "xapp-alpha2"}); err != nil {
		t.Fatal(err)
	}
	h.waitFor("a reconnect with the new tokens", func() bool { return h.connections("alpha") == 2 })
	h.waitState(id, Running)

	if err := h.st.SetChannels(ctx, id, store.ScopeListed, []store.Channel{{ID: "C2"}}); err != nil {
		t.Fatal(err)
	}
	h.waitFor("channel C2", func() bool {
		h.mention("alpha", "C2", fmt.Sprint(time.Now().UnixNano()))
		time.Sleep(20 * time.Millisecond)
		return len(h.ag.Turns()) > 0
	})
	if n := h.connections("alpha"); n != 2 {
		t.Errorf("a channel change reconnected: %d connections", n)
	}

	b.Enabled = false
	if err := h.st.UpdateBot(ctx, b); err != nil {
		t.Fatal(err)
	}
	h.waitState(id, Stopped)
	h.waitSaved(id, Stopped)

	b.Enabled = true
	if err := h.st.UpdateBot(ctx, b); err != nil {
		t.Fatal(err)
	}
	h.waitState(id, Running)
	if err := h.st.DeleteBot(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.waitState(id, Stopped)
	h.waitSaved(id, Stopped)
}

// Statuses are saved again every StatusRefresh, so a reader can tell a
// fleet that stopped.
func TestStatusRefresh(t *testing.T) {
	h := newHarness(t)
	h.fleet.cfg.StatusRefresh = 20 * time.Millisecond
	id := h.addBot("alpha", true, "C1")
	h.run()
	h.waitSaved(id, Running)
	sts, _ := h.st.ListBotStatus(context.Background())
	first := sts[id].ReportedAt
	h.waitFor("a refreshed status", func() bool {
		sts, _ := h.st.ListBotStatus(context.Background())
		return sts[id].ReportedAt.After(first)
	})
}

func TestStartStop(t *testing.T) {
	h := newHarness(t)
	id := h.addBot("alpha", false, "C1")
	if err := h.fleet.Start(id); !errors.Is(err, ErrNotRunning) {
		t.Errorf("Start before Run: err = %v, want ErrNotRunning", err)
	}
	h.run()
	if err := h.fleet.Start(id); err != nil {
		t.Fatal(err)
	}
	h.waitState(id, Running)
	h.fleet.Stop(id)
	if got := h.fleet.Status(id).State; got != Stopped {
		t.Errorf("after Stop: %s", got)
	}
	// A restart builds a new connection from the saved tokens.
	if err := h.fleet.Start(id); err != nil {
		t.Fatal(err)
	}
	h.waitState(id, Running)
	if err := h.fleet.Start(id); err != nil {
		t.Fatal(err)
	}
	h.waitState(id, Running)
	h.mu.Lock()
	made := h.made["xoxb-alpha"]
	h.mu.Unlock()
	if made != 3 {
		t.Errorf("connections made = %d, want 3", made)
	}
}

func TestReload(t *testing.T) {
	h := newHarness(t)
	id := h.addBot("alpha", true)
	h.run()
	h.waitState(id, Running)
	h.mention("alpha", "C1", "1.1")
	time.Sleep(20 * time.Millisecond)
	if n := len(h.ag.Turns()); n != 0 {
		t.Fatalf("answered with no channels: %d turns", n)
	}

	if err := h.st.SetChannels(context.Background(), id, store.ScopeListed, []store.Channel{{ID: "C1"}}); err != nil {
		t.Fatal(err)
	}
	if err := h.fleet.Reload(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	h.mention("alpha", "C1", "1.2")
	h.waitFor("a turn", func() bool { return len(h.ag.Turns()) == 1 })
	h.mu.Lock()
	made := h.made["xoxb-alpha"]
	h.mu.Unlock()
	if made != 1 {
		t.Errorf("Reload reconnected: %d connections", made)
	}

	// Scopes: every channel the bot is in, then a user list nobody is on.
	ctx := context.Background()
	if err := h.st.SetChannels(ctx, id, store.ScopeAll, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.fleet.Reload(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.mention("alpha", "C9", "1.3")
	h.waitFor("a turn in an unlisted channel", func() bool { return len(h.ag.Turns()) == 2 })
	if err := h.st.SetUsers(ctx, id, store.ScopeListed, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.fleet.Reload(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.mention("alpha", "C9", "1.4")
	time.Sleep(20 * time.Millisecond)
	if n := len(h.ag.Turns()); n != 2 {
		t.Errorf("answered with an empty user list: %d turns", n)
	}

	if err := h.fleet.Reload(context.Background(), store.NewBotID()); err != nil {
		t.Errorf("Reload of a bot that isn't running: %v", err)
	}
}

func TestFailedBotRetries(t *testing.T) {
	h := newHarness(t)
	h.fail["xoxb-alpha"] = errors.New("invalid_auth")
	id := h.addBot("alpha", true, "C1")
	ok := h.addBot("beta", true, "C2")
	h.run()
	h.waitState(id, Failed)
	if msg := h.fleet.Status(id).Message; !strings.Contains(msg, "invalid_auth") {
		t.Errorf("message = %q", msg)
	}
	h.waitFor("retries", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.made["xoxb-alpha"] >= 3
	})
	if got := h.fleet.Status(ok).State; got != Running {
		t.Errorf("the other bot is %s", got)
	}

	h.mu.Lock()
	delete(h.fail, "xoxb-alpha")
	h.mu.Unlock()
	h.waitState(id, Running)
}

func TestMissingTokens(t *testing.T) {
	h := newHarness(t)
	b, err := h.st.CreateBot(context.Background(), store.Bot{ID: store.NewBotID(), Name: "bare", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	h.run()
	h.waitState(b.ID, Failed)
	if msg := h.fleet.Status(b.ID).Message; !strings.Contains(msg, "no Slack tokens") {
		t.Errorf("message = %q", msg)
	}
}
