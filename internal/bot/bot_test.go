package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	agentfake "github.com/noi/sibot/internal/client/agent/fake"
	"github.com/noi/sibot/internal/client/chat"
	chatfake "github.com/noi/sibot/internal/client/chat/fake"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/sqlite"
)

const (
	team    = "T1"
	channel = "C1"
	rootTS  = "1700000000.000100"
)

var (
	spec      = SessionSpec{Agent: agent.AgentRef{ID: "agent_1", Version: 3}, EnvironmentID: "env_1"}
	threadKey = store.ThreadKey{TeamID: team, ChannelID: channel, RootTS: rootTS}
)

// recChat records every edit, not just the latest content, and counts the
// handler calls that have returned.
type recChat struct {
	*chatfake.Client
	mu      sync.Mutex
	updates []chat.Content
	handled int
}

func (r *recChat) Run(ctx context.Context, h chat.Handler) error {
	return r.Client.Run(ctx, func(ctx context.Context, m chat.Inbound) {
		h(ctx, m)
		r.mu.Lock()
		r.handled++
		r.mu.Unlock()
	})
}

func (r *recChat) Handled() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.handled
}

func (r *recChat) Update(ctx context.Context, ref chat.MessageRef, c chat.Content) error {
	r.mu.Lock()
	r.updates = append(r.updates, c)
	r.mu.Unlock()
	return r.Client.Update(ctx, ref, c)
}

func (r *recChat) Updates() []chat.Content {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]chat.Content(nil), r.updates...)
}

type harness struct {
	t      *testing.T
	ag     *agentfake.Client
	chat   *recChat
	st     store.BotStore
	now    *clock
	bot    *Bot
	cancel context.CancelFunc
	done   chan error
	seq    int
	ts     int
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newHarness(t *testing.T, opts ...func(*Config)) *harness {
	t.Helper()
	now := &clock{t: time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)}
	st, err := sqlite.Open(context.Background(), sqlite.Config{Path: sqlite.Memory, Now: now.Now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := &harness{t: t, ag: agentfake.New(), chat: &recChat{Client: chatfake.New()}, st: st.Bot(""), now: now}
	h.chat.SetUser(chat.User{ID: "U1", Name: "alice", DisplayName: "Alice"})
	cfg := Config{
		Agent:          h.ag,
		Chat:           h.chat,
		Store:          h.st,
		Channels:       map[string]Channel{channel: {Session: spec}},
		AllUsers:       true,
		IdleArchive:    72 * time.Hour,
		SweepInterval:  time.Hour,
		UpdateInterval: time.Millisecond,
		Logger:         slog.New(slog.DiscardHandler),
	}
	for _, o := range opts {
		o(&cfg)
	}
	h.bot, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) start() {
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	h.done = make(chan error, 1)
	go func() { h.done <- h.bot.Run(ctx) }()
	h.t.Cleanup(h.stop)
}

func (h *harness) stop() {
	if h.cancel == nil {
		return
	}
	h.cancel()
	h.cancel = nil
	select {
	case err := <-h.done:
		if err != nil {
			h.t.Errorf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		h.t.Error("Run didn't return")
	}
}

func (h *harness) deliver(m chat.Inbound) chat.Inbound {
	h.t.Helper()
	h.seq++
	if m.EventID == "" {
		m.EventID = "Ev" + string(rune('A'+h.seq))
	}
	if m.TeamID == "" {
		m.TeamID = team
	}
	if m.ChannelID == "" {
		m.ChannelID = channel
	}
	if m.UserID == "" {
		m.UserID = "U1"
	}
	if m.TS == "" {
		m.TS = h.nextTS()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.chat.Deliver(ctx, m); err != nil {
		h.t.Fatal(err)
	}
	return m
}

// nextTS leaves room after each message for the replies the fake posts,
// which take the next microseconds.
func (h *harness) nextTS() string {
	h.ts += 10
	return fmt.Sprintf("1700000000.%06d", 200+h.ts)
}

func (h *harness) mention(text string) chat.Inbound {
	h.t.Helper()
	return h.deliver(chat.Inbound{TS: rootTS, Text: "<@UBOT> " + text})
}

// reply is a reply in the thread that mentions the bot.
func (h *harness) reply(text string) chat.Inbound {
	h.t.Helper()
	return h.deliver(chat.Inbound{ThreadTS: rootTS, Text: "<@UBOT> " + text})
}

// chatter is a reply in the thread without a mention, which never reaches
// the handler.
func (h *harness) chatter(user, text string) chat.Message {
	m := chat.Message{TS: h.nextTS(), UserID: user, Text: text}
	h.chat.AddReply(channel, rootTS, m)
	return m
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// idle waits until every delivered message has been handled. A queued
// message's handler returns at once, but the worker's only after the queue
// is empty, so this covers turns started for queued messages too.
func (h *harness) idle() {
	h.t.Helper()
	eventually(h.t, "turns to finish", func() bool { return h.chat.Handled() == h.seq })
}

func (h *harness) messages() []chatfake.Message { return h.chat.Messages() }

func (h *harness) lastMessage() chatfake.Message {
	h.t.Helper()
	ms := h.messages()
	if len(ms) == 0 {
		h.t.Fatal("nothing posted")
	}
	return ms[len(ms)-1]
}

func script(evs ...agent.Event) agentfake.Responder {
	return func(agent.SessionID, agent.UserMessage) []agent.Event { return evs }
}

// heldAgent delivers a turn's events up to the first MessageDone, then holds
// the stream until release is closed. The fake sends a whole turn at once, so
// without the hold the turn can end before the reply's first in-progress edit
// and the final edit legitimately replaces them all.
type heldAgent struct {
	*agentfake.Client
	release chan struct{}
}

func (a *heldAgent) RunTurn(ctx context.Context, id agent.SessionID, msg agent.UserMessage) (<-chan agent.Event, error) {
	in, err := a.Client.RunTurn(ctx, id, msg)
	if err != nil {
		return nil, err
	}
	out := make(chan agent.Event)
	go func() {
		defer close(out)
		for ev := range in {
			if _, ok := ev.(agent.MessageDone); ok {
				select {
				case <-a.release:
				case <-ctx.Done():
					return
				}
			}
			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func TestMentionStreamsReply(t *testing.T) {
	held := &heldAgent{release: make(chan struct{})}
	h := newHarness(t, func(c *Config) {
		held.Client = c.Agent.(*agentfake.Client)
		c.Agent = held
	})
	h.ag.Respond = script(
		agent.TextDelta{MessageID: "m1", Text: "Hel"},
		agent.TextDelta{MessageID: "m1", Text: "lo"},
		agent.MessageDone{MessageID: "m1", Text: "Hello!"},
		agent.TurnEnded{Reason: agent.EndTurn, Usage: agent.Usage{InputTokens: 10, OutputTokens: 5}},
	)
	h.start()
	h.mention("hi")
	eventually(t, "in-progress edit with the streamed text", func() bool {
		ups := h.chat.Updates()
		return len(ups) > 0 && ups[len(ups)-1].Markdown == "Hello"
	})
	close(held.release)
	h.idle()

	ms := h.messages()
	if len(ms) != 1 {
		t.Fatalf("posted %d messages, want 1", len(ms))
	}
	if ms[0].ThreadTS != rootTS {
		t.Errorf("posted in thread %q, want %q", ms[0].ThreadTS, rootTS)
	}
	want := chat.Content{Markdown: "Hello!", Footer: "10 in · 5 out tokens"}
	if ms[0].Content != want {
		t.Errorf("final content = %+v, want %+v", ms[0].Content, want)
	}
	ups := h.chat.Updates()
	if last := ups[len(ups)-1]; last != want {
		t.Errorf("last edit = %+v, want %+v", last, want)
	}
	for _, u := range ups[:len(ups)-1] {
		if !strings.Contains(u.Footer, "Thinking") {
			t.Errorf("in-progress edit without status: %+v", u)
		}
		if !strings.HasPrefix("Hello!", u.Markdown) {
			t.Errorf("in-progress body %q", u.Markdown)
		}
	}

	turns := h.ag.Turns()
	if len(turns) != 1 {
		t.Fatalf("%d turns", len(turns))
	}
	msg := turns[0].Message.Text
	if !strings.HasPrefix(msg, `<slack_message user_id="U1" user_name="Alice" ts="`+rootTS+`">`) ||
		!strings.Contains(msg, "<@UBOT> hi") || !strings.HasSuffix(msg, "</slack_message>") {
		t.Errorf("message sent = %q", msg)
	}
	s, err := h.ag.GetSession(context.Background(), turns[0].Session)
	if err != nil {
		t.Fatal(err)
	}
	if s.Agent != spec.Agent || s.EnvironmentID != spec.EnvironmentID || s.Metadata["slack_thread_ts"] != rootTS {
		t.Errorf("session = %+v", s)
	}
	th, err := h.st.GetThread(context.Background(), threadKey)
	if err != nil || th.SessionID != s.ID || th.StartedBy != "U1" || th.Turns != 1 {
		t.Errorf("thread = %+v, %v; want U1's session with one turn", th, err)
	}
}

func TestReplyWithMentionContinuesSession(t *testing.T) {
	h := newHarness(t)
	h.start()
	h.mention("first")
	h.idle()
	h.reply("second")
	h.idle()

	turns := h.ag.Turns()
	if len(turns) != 2 || turns[0].Session != turns[1].Session {
		t.Fatalf("turns = %+v, want two in one session", turns)
	}
	if ms := h.messages(); len(ms) != 2 || !strings.Contains(ms[1].Content.Markdown, "second") {
		t.Errorf("messages = %+v", ms)
	}
}

// Replies without a mention start nothing; the next mention brings them to
// the agent as context, once, apart from the message it answers.
func TestChatterGoesWithNextMention(t *testing.T) {
	h := newHarness(t)
	h.chat.SetUser(chat.User{ID: "U2", Name: "bob", DisplayName: "Bob"})
	h.start()
	h.mention("first")
	h.idle()

	h.chatter("U2", "I think it's the cache")
	h.chatter("U1", "or the DNS")
	if n := len(h.ag.Turns()); n != 1 {
		t.Fatalf("%d turns after replies without a mention, want 1", n)
	}
	if n := len(h.messages()); n != 1 {
		t.Fatalf("%d posts after replies without a mention, want 1", n)
	}

	h.reply("which one?")
	h.idle()
	turns := h.ag.Turns()
	if len(turns) != 2 || turns[0].Session != turns[1].Session {
		t.Fatalf("turns = %+v, want two in one session", turns)
	}
	got := turns[1].Message.Text
	parts := strings.Split(got, "\n\n")
	if len(parts) != 3 {
		t.Fatalf("message sent = %q, want two context messages and the mention", got)
	}
	if !strings.HasPrefix(parts[0], `<slack_message user_id="U2" user_name="Bob" ts="`) ||
		!strings.Contains(parts[0], `context="true">`) || !strings.Contains(parts[0], "the cache") {
		t.Errorf("first context message = %q", parts[0])
	}
	if !strings.Contains(parts[1], `context="true">`) || !strings.Contains(parts[1], "the DNS") {
		t.Errorf("second context message = %q", parts[1])
	}
	if strings.Contains(parts[2], "context=") || !strings.Contains(parts[2], "which one?") {
		t.Errorf("mention = %q", parts[2])
	}
	if strings.Contains(got, "from_you") || strings.Contains(got, "first") {
		t.Errorf("what the session already saw was sent again: %q", got)
	}

	h.reply("thanks")
	h.idle()
	if got := h.ag.Turns()[2].Message.Text; strings.Contains(got, "context=") {
		t.Errorf("context sent twice: %q", got)
	}
	if q := h.chat.ReplyQueries(); len(q) != 2 || q[0].Oldest != rootTS {
		t.Errorf("ListReplies calls = %+v, want two, the first after the root", q)
	}
}

// A first mention in a thread someone else started reads the thread from
// its root.
func TestFirstMentionInThreadReadsThread(t *testing.T) {
	h := newHarness(t)
	h.chat.AddReply(channel, rootTS, chat.Message{TS: rootTS, UserID: "U2", Text: "deploy failed"})
	h.chatter("U2", "log attached")
	h.start()
	h.reply("what went wrong?")
	h.idle()
	got := h.ag.Turns()[0].Message.Text
	if strings.Count(got, `context="true"`) != 2 || strings.Index(got, "deploy failed") > strings.Index(got, "log attached") {
		t.Errorf("message sent = %q", got)
	}
	if q := h.chat.ReplyQueries(); len(q) != 1 || q[0].Oldest != "" {
		t.Errorf("ListReplies calls = %+v", q)
	}
}

func TestContextTrimmed(t *testing.T) {
	h := newHarness(t)
	h.start()
	h.mention("first")
	h.idle()
	for i := range maxContextMessages + 5 {
		h.chatter("U2", fmt.Sprintf("note %d", i))
	}
	h.reply("summary?")
	h.idle()
	got := h.ag.Turns()[1].Message.Text
	if n := strings.Count(got, `context="true"`); n != maxContextMessages {
		t.Errorf("%d context messages, want %d", n, maxContextMessages)
	}
	if !strings.HasPrefix(got, "[sibot: 5 earlier messages") || strings.Contains(got, "note 4\n") || !strings.Contains(got, "note 5\n") {
		t.Errorf("message sent = %q", got)
	}

	if n := len(trimContext([]chat.Message{{Text: strings.Repeat("x", maxContextChars)}, {Text: "y"}}).msgs); n != 1 {
		t.Errorf("kept %d messages past the character limit, want 1", n)
	}
}

func TestContextReadFails(t *testing.T) {
	h := newHarness(t)
	h.start()
	h.mention("first")
	h.idle()
	h.chat.SetRepliesErr(errors.New("missing_scope"))
	h.reply("second")
	h.idle()
	turns := h.ag.Turns()
	if len(turns) != 2 || !strings.Contains(turns[1].Message.Text, "second") {
		t.Fatalf("turns = %+v", turns)
	}
	if f := h.lastMessage().Content.Footer; !strings.Contains(f, noticeNoContext) {
		t.Errorf("footer = %q, want the notice", f)
	}
}

func TestDuplicateEvent(t *testing.T) {
	h := newHarness(t)
	h.start()
	h.deliver(chat.Inbound{EventID: "Ev1", TS: rootTS, Text: "hi"})
	h.idle()
	h.deliver(chat.Inbound{EventID: "Ev1", TS: rootTS, Text: "hi"})
	h.idle()
	if n := len(h.ag.Turns()); n != 1 {
		t.Errorf("%d turns, want 1", n)
	}
}

func TestNotAllowed(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.AllowedUsers, c.AllUsers = []string{"U1"}, false })
	h.start()
	h.deliver(chat.Inbound{ChannelID: "C2", TS: rootTS, Text: "hi"})
	h.deliver(chat.Inbound{UserID: "U2", TS: rootTS, Text: "hi"})
	h.idle()
	if len(h.ag.Turns()) != 0 || len(h.messages()) != 0 {
		t.Errorf("answered: turns %+v, messages %+v", h.ag.Turns(), h.messages())
	}
	h.deliver(chat.Inbound{UserID: "U1", TS: rootTS, Text: "hi"})
	h.idle()
	if len(h.ag.Turns()) != 1 {
		t.Error("allowed user not answered")
	}
}

// Reconfigure changes who is answered without dropping the connection.
func TestReconfigure(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.Channels = nil })
	h.start()
	h.mention("hi")
	h.idle()
	if len(h.ag.Turns()) != 0 {
		t.Fatal("answered before the channel was added")
	}
	err := h.bot.Reconfigure(Settings{
		Channels:     map[string]Channel{channel: {Session: spec}},
		AllowedUsers: []string{"U1"},
		IdleArchive:  time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.deliver(chat.Inbound{UserID: "U2", TS: rootTS, Text: "<@UBOT> hi"})
	h.idle()
	if len(h.ag.Turns()) != 0 {
		t.Fatal("answered a user not in the new allowed users")
	}
	h.mention("hi again")
	h.idle()
	if len(h.ag.Turns()) != 1 {
		t.Errorf("turns = %+v, want one after adding the channel", h.ag.Turns())
	}
	if err := h.bot.Reconfigure(Settings{IdleArchive: 0}); err == nil {
		t.Error("Reconfigure without IdleArchive: no error")
	}
}

// AllChannels answers in channels that aren't listed, with its own
// sessions; a listed channel keeps its own.
func TestAllChannels(t *testing.T) {
	other := SessionSpec{Agent: agent.AgentRef{ID: "agent_2", Version: 1}, EnvironmentID: "env_2"}
	h := newHarness(t, func(c *Config) { c.AllChannels = &other })
	h.start()
	h.deliver(chat.Inbound{ChannelID: "C2", TS: rootTS, Text: "<@UBOT> hi"})
	h.idle()
	h.mention("hi")
	h.idle()
	turns := h.ag.Turns()
	if len(turns) != 2 || turns[0].Session == turns[1].Session {
		t.Fatalf("turns = %+v, want one per channel, each in its own session", turns)
	}
	agents := map[string]bool{}
	for _, tu := range turns {
		agents[h.ag.SessionInput(tu.Session).Agent.ID] = true
	}
	if !agents["agent_1"] || !agents["agent_2"] {
		t.Errorf("session agents = %v, want agent_1 (listed) and agent_2 (all)", agents)
	}
}

// Without AllUsers, an empty user list answers no one: it never falls back
// to everyone.
func TestNoUsersAnswersNoOne(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.AllUsers = false })
	h.start()
	h.mention("hi")
	h.idle()
	if len(h.ag.Turns()) != 0 || len(h.messages()) != 0 {
		t.Error("answered with an empty user list")
	}
}

func TestNoChannelsAnswersNoOne(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.Channels = nil })
	h.start()
	h.mention("hi")
	h.idle()
	if len(h.ag.Turns()) != 0 || len(h.messages()) != 0 {
		t.Error("answered without allowed channels")
	}
}

// Messages that arrive while a turn runs go to the agent together, as one
// turn after it.
func TestQueuedMessagesBatched(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	h.ag.Respond = func(id agent.SessionID, msg agent.UserMessage) []agent.Event {
		if strings.Contains(msg.Text, "first") {
			<-release
		}
		return agentfake.Echo(id, msg)
	}
	h.start()
	h.mention("first")
	eventually(t, "first turn to start", func() bool { return len(h.ag.Turns()) == 1 })
	h.reply("second")
	h.reply("third")
	eventually(t, "messages to queue", func() bool {
		h.bot.mu.Lock()
		defer h.bot.mu.Unlock()
		q := h.bot.threads[threadKey]
		return q != nil && len(q.pending) == 2
	})
	close(release)
	h.idle()

	turns := h.ag.Turns()
	if len(turns) != 2 {
		t.Fatalf("%d turns, want 2", len(turns))
	}
	if turns[0].Session != turns[1].Session {
		t.Error("second turn in another session")
	}
	second := turns[1].Message.Text
	if strings.Count(second, "<slack_message ") != 2 ||
		strings.Index(second, "second") > strings.Index(second, "third") {
		t.Errorf("batched message = %q", second)
	}
	if n := len(h.messages()); n != 2 {
		t.Errorf("%d replies, want 2", n)
	}
}

func TestStopReasons(t *testing.T) {
	for _, tt := range []struct {
		reason agent.StopReason
		want   string
	}{
		{agent.RequiresAction, "approval"},
		{agent.BudgetReached, "budget"},
		{agent.Refusal, "declined"},
		{agent.RetriesExhausted, "repeated errors"},
		{agent.OtherReason, "without an answer"},
	} {
		t.Run(string(tt.reason), func(t *testing.T) {
			h := newHarness(t)
			h.ag.Respond = script(
				agent.TextDelta{MessageID: "m1", Text: "partial"},
				agent.TurnEnded{Reason: tt.reason},
			)
			h.start()
			h.mention("hi")
			h.idle()
			got := h.lastMessage().Content
			if !strings.HasPrefix(got.Markdown, "⚠️") || !strings.Contains(got.Markdown, tt.want) {
				t.Errorf("body = %q, want a warning about %q", got.Markdown, tt.want)
			}
			if strings.Contains(got.Markdown, "partial") {
				t.Error("unfinished text posted as the answer")
			}
		})
	}
}

func TestEmptyReply(t *testing.T) {
	h := newHarness(t)
	h.ag.Respond = script(agent.TurnEnded{Reason: agent.EndTurn})
	h.start()
	h.mention("hi")
	h.idle()
	if got := h.lastMessage().Content; got.Markdown != msgEmpty || got.Footer != "" {
		t.Errorf("content = %+v", got)
	}
}

func TestSeveralMessagesInATurn(t *testing.T) {
	h := newHarness(t)
	h.ag.Respond = script(
		agent.MessageDone{MessageID: "m1", Text: "Let me check."},
		agent.ToolUse{ID: "t1", Name: "bash"},
		agent.ToolResult{ToolUseID: "t1"},
		agent.TextDelta{MessageID: "m2", Text: "Done"},
		agent.MessageDone{MessageID: "m2", Text: "Done."},
		agent.TurnEnded{Reason: agent.EndTurn},
	)
	h.start()
	h.mention("hi")
	h.idle()
	if got := h.lastMessage().Content.Markdown; got != "Let me check.\n\nDone." {
		t.Errorf("body = %q", got)
	}
	// In-progress edits are coalesced, so the tool status may never show;
	// it must not outlive the turn, though.
	if f := h.lastMessage().Content.Footer; strings.Contains(f, "bash") || strings.Contains(f, "Thinking") {
		t.Errorf("final footer = %q", f)
	}
}

func TestStreamFailed(t *testing.T) {
	h := newHarness(t)
	h.ag.Respond = script(
		agent.TextDelta{MessageID: "m1", Text: "partial"},
		agent.StreamFailed{Err: errors.New("connection reset")},
	)
	h.start()
	h.mention("hi")
	h.idle()
	if got := h.lastMessage().Content.Markdown; got != msgStreamFailed {
		t.Errorf("body = %q", got)
	}
	if n := len(h.ag.Interrupts()); n != 1 {
		t.Errorf("%d interrupts, want 1", n)
	}
	// The thread keeps its session: the next message continues it.
	h.reply("again")
	h.idle()
	if turns := h.ag.Turns(); len(turns) != 2 || turns[0].Session != turns[1].Session {
		t.Errorf("turns = %+v", turns)
	}
}

func TestArchivedThread(t *testing.T) {
	h := newHarness(t)
	h.start()
	h.mention("first")
	h.idle()
	if err := h.st.MarkThreadArchived(context.Background(), threadKey); err != nil {
		t.Fatal(err)
	}

	h.chatter("U2", "no mention")
	h.reply("back")
	h.idle()
	turns := h.ag.Turns()
	if len(turns) != 2 || turns[0].Session == turns[1].Session {
		t.Fatalf("turns = %+v, want a second turn in a new session", turns)
	}
	// The new session gets the whole thread, its own earlier answer too.
	got := turns[1].Message.Text
	if strings.Count(got, `context="true"`) != 3 || strings.Count(got, `from_you="true"`) != 1 ||
		!strings.Contains(got, "first") || !strings.Contains(got, "no mention") {
		t.Errorf("message sent = %q", got)
	}
	if f := h.lastMessage().Content.Footer; !strings.Contains(f, noticeNewSession) {
		t.Errorf("footer = %q, want the new-session notice", f)
	}
	th, err := h.st.GetThread(context.Background(), threadKey)
	if err != nil || th.Archived() || th.SessionID != turns[1].Session {
		t.Errorf("thread = %+v, %v", th, err)
	}
}

func TestTerminatedSessionReplaced(t *testing.T) {
	h := newHarness(t)
	h.start()
	h.mention("first")
	h.idle()
	old := h.ag.Turns()[0].Session
	h.ag.SetSessionStatus(old, agent.StatusTerminated)

	h.reply("second")
	h.idle()
	turns := h.ag.Turns()
	if len(turns) != 2 || turns[1].Session == old {
		t.Fatalf("turns = %+v, want the second in a new session", turns)
	}
	got := h.lastMessage().Content
	if !strings.Contains(got.Markdown, "second") || !strings.Contains(got.Footer, noticeNewSession) {
		t.Errorf("content = %+v", got)
	}
	if th, _ := h.st.GetThread(context.Background(), threadKey); th.SessionID != turns[1].Session {
		t.Errorf("thread still on %s", th.SessionID)
	}
}

func TestTerminatedDuringTurn(t *testing.T) {
	h := newHarness(t)
	h.ag.Respond = func(id agent.SessionID, _ agent.UserMessage) []agent.Event {
		h.ag.SetSessionStatus(id, agent.StatusTerminated)
		return []agent.Event{agent.TurnEnded{Reason: agent.OtherReason}}
	}
	h.start()
	h.mention("hi")
	h.idle()
	if got := h.lastMessage().Content.Markdown; got != msgEnded {
		t.Errorf("body = %q", got)
	}
	if th, err := h.st.GetThread(context.Background(), threadKey); err != nil || !th.Archived() {
		t.Errorf("thread = %+v, %v; want archived", th, err)
	}
}

func TestShutdownMidTurn(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	h.ag.Respond = func(agent.SessionID, agent.UserMessage) []agent.Event {
		<-release
		return []agent.Event{agent.TextDelta{MessageID: "m1", Text: "late"}, agent.TurnEnded{Reason: agent.EndTurn}}
	}
	h.start()
	h.mention("first")
	eventually(t, "turn to start", func() bool { return len(h.ag.Turns()) == 1 })
	h.reply("queued")
	eventually(t, "message to queue", func() bool {
		h.bot.mu.Lock()
		defer h.bot.mu.Unlock()
		q := h.bot.threads[threadKey]
		return q != nil && len(q.pending) == 1
	})
	h.cancel()
	close(release)
	h.cancel = nil
	if err := <-h.done; err != nil {
		t.Fatal(err)
	}

	ms := h.messages()
	if len(ms) != 2 || ms[0].Content.Markdown != msgStopped || ms[1].Content.Markdown != msgStoppedQueued {
		t.Errorf("messages = %+v", ms)
	}
	if n := len(h.ag.Interrupts()); n != 1 {
		t.Errorf("%d interrupts, want 1", n)
	}
	if n := len(h.ag.Turns()); n != 1 {
		t.Errorf("%d turns, want the queued message not sent", n)
	}
}

// lostRace makes another process attach a session to the thread just before
// the bot does.
type lostRace struct {
	store.BotStore
	other agent.SessionID
}

func (s lostRace) CreateThread(ctx context.Context, key store.ThreadKey, id agent.SessionID, startedBy string) (store.Thread, error) {
	if _, err := s.BotStore.CreateThread(ctx, key, s.other, "U9"); err != nil {
		return store.Thread{}, err
	}
	return s.BotStore.CreateThread(ctx, key, id, startedBy)
}

func TestCreateThreadRace(t *testing.T) {
	h := newHarness(t)
	other, err := h.ag.CreateSession(context.Background(), agent.CreateSessionInput{Agent: spec.Agent})
	if err != nil {
		t.Fatal(err)
	}
	h.bot.store = lostRace{BotStore: h.st, other: other.ID}
	h.start()
	h.mention("hi")
	h.idle()

	turns := h.ag.Turns()
	if len(turns) != 1 || turns[0].Session != other.ID {
		t.Fatalf("turns = %+v, want one in the other process's session", turns)
	}
	// The session the bot made for itself is archived, not leaked.
	s, err := h.ag.GetSession(context.Background(), "sess_2")
	if err != nil || s.Status != agent.StatusArchived {
		t.Errorf("unused session = %+v, %v", s, err)
	}
}

func TestSweep(t *testing.T) {
	h := newHarness(t)
	h.start()
	h.mention("hi")
	h.idle()
	sid := h.ag.Turns()[0].Session
	h.stop()

	ctx := context.Background()
	h.bot.sweep(ctx)
	if th, _ := h.st.GetThread(ctx, threadKey); th.Archived() {
		t.Fatal("archived before going idle")
	}

	h.now.Advance(72 * time.Hour)
	// A thread with a turn running is left alone.
	if !h.bot.claim(threadKey) {
		t.Fatal("claim")
	}
	h.bot.sweep(ctx)
	if th, _ := h.st.GetThread(ctx, threadKey); th.Archived() {
		t.Error("archived a busy thread")
	}
	h.bot.work(ctx, threadKey)

	h.bot.sweep(ctx)
	th, err := h.st.GetThread(ctx, threadKey)
	if err != nil || !th.Archived() {
		t.Errorf("thread = %+v, %v; want archived", th, err)
	}
	if s, _ := h.ag.GetSession(ctx, sid); s.Status != agent.StatusArchived {
		t.Errorf("session status = %s", s.Status)
	}
}

func TestSweepPrunesEvents(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if _, err := h.st.MarkEventSeen(ctx, "Ev1"); err != nil {
		t.Fatal(err)
	}
	h.now.Advance(store.EventRetention + time.Minute)
	h.bot.sweep(ctx)
	if first, _ := h.st.MarkEventSeen(ctx, "Ev1"); !first {
		t.Error("event ID not pruned")
	}
}

func TestNewValidates(t *testing.T) {
	base := func() Config {
		return Config{
			Agent: agentfake.New(), Chat: chatfake.New(), Store: struct{ Store }{},
			Channels:    map[string]Channel{channel: {Session: spec}},
			IdleArchive: time.Hour,
		}
	}
	for name, mod := range map[string]func(*Config){
		"no store": func(c *Config) { c.Store = nil },
		"no idle":  func(c *Config) { c.IdleArchive = 0 },
		"no environment": func(c *Config) {
			c.Channels[channel] = Channel{Session: SessionSpec{Agent: spec.Agent}}
		},
		"no environment for all channels": func(c *Config) { c.AllChannels = &SessionSpec{Agent: spec.Agent} },
	} {
		cfg := base()
		mod(&cfg)
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := New(base()); err != nil {
		t.Error(err)
	}
}
