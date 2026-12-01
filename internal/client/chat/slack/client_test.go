package slack

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/noi/sibot/internal/client/chat"
)

const (
	testBotToken = "xoxb-test-bot-token"
	testAppToken = "xapp-test-app-token"
)

// token is the bearer token or, as slack-go sends it for some methods, the
// form's token field.
type recorded struct {
	path, token string
	form        url.Values
}

type stubSlack struct {
	t      *testing.T
	srv    *httptest.Server
	routes map[string]string
	// pages, when set for a method, answers by the request's cursor
	// ("" for the first page) instead of routes.
	pages map[string]map[string]string
	// respond, when set and it answers ok, overrides both.
	respond func(method string, form url.Values) (body string, ok bool)

	mu   sync.Mutex
	reqs []recorded

	// For Run: fixtures sent over the WebSocket once it's open, and the
	// envelope IDs the client acked.
	envelopes []string
	acks      chan string
}

// newStubSlack answers Web API methods with canned JSON bodies (unknown
// methods get Slack's unknown_method error) and serves the Socket Mode
// WebSocket on /ws.
func newStubSlack(t *testing.T, routes map[string]string) *stubSlack {
	t.Helper()
	s := &stubSlack{t: t, routes: routes, acks: make(chan string, 16)}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *stubSlack) client(t *testing.T, cfg Config) *Client {
	t.Helper()
	cfg.BotToken, cfg.AppToken = testBotToken, testAppToken
	cfg.APIURL = s.srv.URL + "/api/"
	cfg.Logger = slog.New(slog.DiscardHandler)
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (s *stubSlack) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/ws" {
		s.serveSocket(w, r)
		return
	}
	_ = r.ParseForm()
	s.mu.Lock()
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" {
		token = r.Form.Get("token")
	}
	s.reqs = append(s.reqs, recorded{r.URL.Path, token, r.Form})
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	method := strings.TrimPrefix(r.URL.Path, "/api/")
	if method == "apps.connections.open" {
		_, _ = io.WriteString(w, `{"ok":true,"url":"ws`+strings.TrimPrefix(s.srv.URL, "http")+`/ws"}`)
		return
	}
	body, ok := s.routes[method]
	if p, paged := s.pages[method]; paged {
		body, ok = p[r.Form.Get("cursor")]
	}
	if s.respond != nil {
		if b, answered := s.respond(method, r.Form); answered {
			body, ok = b, true
		}
	}
	if !ok {
		body = `{"ok":false,"error":"unknown_method"}`
	}
	_, _ = io.WriteString(w, body)
}

func (s *stubSlack) serveSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
	if err != nil {
		s.t.Error(err)
		return
	}
	defer func() { _ = conn.Close() }()
	if err := conn.WriteJSON(map[string]any{"type": "hello", "num_connections": 1}); err != nil {
		return
	}
	for _, name := range s.envelopes {
		raw, err := os.ReadFile(filepath.Join("testdata", name+".json"))
		if err != nil {
			s.t.Error(err)
			return
		}
		if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
			return
		}
	}
	for {
		var ack struct {
			EnvelopeID string `json:"envelope_id"`
		}
		if err := conn.ReadJSON(&ack); err != nil {
			return
		}
		s.acks <- ack.EnvelopeID
	}
}

func (s *stubSlack) requests() []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recorded(nil), s.reqs...)
}

func (s *stubSlack) only(t *testing.T, path string) recorded {
	t.Helper()
	var got []recorded
	for _, r := range s.requests() {
		if r.path == path {
			got = append(got, r)
		}
	}
	if len(got) != 1 {
		t.Fatalf("%d requests to %s, want 1 (all: %v)", len(got), path, s.requests())
	}
	return got[0]
}

func TestNewChecksTokens(t *testing.T) {
	tests := []struct {
		name, bot, app, wantErr string
	}{
		{"ok", "xoxb-1", "xapp-1", ""},
		{"swapped", "xapp-1", "xoxb-1", "look swapped"},
		{"bot token missing", "", "xapp-1", "bot token is empty"},
		{"app token missing", "xoxb-1", "", "app token is empty"},
		{"user token", "xoxp-1", "xapp-1", `wrong prefix, want "xoxb-"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(Config{BotToken: tt.bot, AppToken: tt.app})
			if tt.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
			}
			if strings.Contains(err.Error(), "-1") {
				t.Errorf("error leaks the token: %v", err)
			}
		})
	}
}

func TestPost(t *testing.T) {
	s := newStubSlack(t, map[string]string{
		"chat.postMessage": `{"ok":true,"channel":"C0GENERAL","ts":"1764396010.000200","message":{"type":"message","text":"x"}}`,
	})
	c := s.client(t, Config{})

	ref, err := c.Post(context.Background(), "C0GENERAL", "1764396000.000100", chat.Content{
		Markdown: "## Summary\n\n- **one**\n- [two](https://e.com)",
		Footer:   "_thinking…_",
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := (chat.MessageRef{ChannelID: "C0GENERAL", TS: "1764396010.000200"}); ref != want {
		t.Errorf("ref = %+v, want %+v", ref, want)
	}

	req := s.only(t, "/api/chat.postMessage")
	if req.token != testBotToken {
		t.Errorf("token = %q, want the bot token", req.token)
	}
	for key, want := range map[string]string{
		"channel":      "C0GENERAL",
		"thread_ts":    "1764396000.000100",
		"text":         "*Summary*\n\n• *one*\n• <https://e.com|two>",
		"unfurl_links": "false",
		"unfurl_media": "false",
	} {
		if got := req.form.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	assertBlocks(t, req.form.Get("blocks"), `[
		{"type":"section","text":{"type":"mrkdwn","text":"*Summary*\n\n• *one*\n• <https://e.com|two>"}},
		{"type":"context","elements":[{"type":"mrkdwn","text":"_thinking…_"}]}
	]`)
}

func TestPostEmptyContent(t *testing.T) {
	s := newStubSlack(t, nil)
	c := s.client(t, Config{})
	if _, err := c.Post(context.Background(), "C1", "", chat.Content{Markdown: " \n"}); !errors.Is(err, errEmptyContent) {
		t.Errorf("err = %v, want errEmptyContent", err)
	}
	if n := len(s.requests()); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}

func TestPostAPIError(t *testing.T) {
	s := newStubSlack(t, map[string]string{"chat.postMessage": `{"ok":false,"error":"channel_not_found"}`})
	c := s.client(t, Config{})
	_, err := c.Post(context.Background(), "C404", "", chat.Content{Markdown: "hi"})
	if err == nil || !strings.Contains(err.Error(), "channel_not_found") || !strings.Contains(err.Error(), "C404") {
		t.Errorf("err = %v", err)
	}
}

func TestUpdate(t *testing.T) {
	s := newStubSlack(t, map[string]string{
		"chat.update": `{"ok":true,"channel":"C0GENERAL","ts":"1764396010.000200","text":"x"}`,
	})
	c := s.client(t, Config{})

	err := c.Update(context.Background(), chat.MessageRef{ChannelID: "C0GENERAL", TS: "1764396010.000200"}, chat.Content{
		Markdown: "Done: `a < b`",
	})
	if err != nil {
		t.Fatal(err)
	}
	req := s.only(t, "/api/chat.update")
	for key, want := range map[string]string{
		"channel": "C0GENERAL",
		"ts":      "1764396010.000200",
		"text":    "Done: `a &lt; b`",
	} {
		if got := req.form.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	assertBlocks(t, req.form.Get("blocks"), `[{"type":"section","text":{"type":"mrkdwn","text":"Done: `+"`a &lt; b`"+`"}}]`)
}

func TestGetUser(t *testing.T) {
	s := newStubSlack(t, map[string]string{
		"users.info": `{"ok":true,"user":{"id":"U0ALICE","name":"alice","is_bot":false,
			"profile":{"display_name":"","real_name":"Alice Example"}}}`,
	})
	c := s.client(t, Config{})

	got, err := c.GetUser(context.Background(), "U0ALICE")
	if err != nil {
		t.Fatal(err)
	}
	want := chat.User{ID: "U0ALICE", Name: "alice", DisplayName: "Alice Example"}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if req := s.only(t, "/api/users.info"); req.form.Get("user") != "U0ALICE" || req.token != testBotToken {
		t.Errorf("request = %+v", req)
	}
}

func assertBlocks(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("blocks %q: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	gj, _ := json.Marshal(g)
	wj, _ := json.Marshal(w)
	if string(gj) != string(wj) {
		t.Errorf("blocks\n got %s\nwant %s", gj, wj)
	}
}

const authTestJSON = `{"ok":true,"url":"https://sandbox.slack.com/","team":"Sandbox","user":"sibot",
	"team_id":"T0SANDBOX","user_id":"U0SIBOT","bot_id":"B0SIBOT"}`

// TestRun drives Run over a stub Socket Mode connection: every envelope is
// acked, including the dropped ones, and the handler runs without holding
// up the acks. In the thread the bot was just mentioned in, a reply without
// a mention is dropped and one with a mention is delivered. A DM is dropped.
// A link to the workspace auth.test names is read as the bot's own.
func TestRun(t *testing.T) {
	s := newStubSlack(t, map[string]string{"auth.test": authTestJSON})
	s.envelopes = []string{
		"app_mention_root",
		"message_thread_reply",
		"message_thread_reply_with_mention",
		"app_mention_in_thread",
		"app_mention_with_link",
		"message_im_root",
		"message_im_from_self",
	}
	c := s.client(t, Config{})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	release := make(chan struct{})
	got := make(chan chat.Inbound, 4)
	runErr := make(chan error, 1)
	go func() {
		runErr <- c.Run(ctx, func(_ context.Context, m chat.Inbound) {
			got <- m
			<-release // a slow handler must not delay later acks
		})
	}()

	acked := map[string]bool{}
	timeout := time.After(5 * time.Second)
	for len(acked) < len(s.envelopes) {
		select {
		case id := <-s.acks:
			acked[id] = true
		case err := <-runErr:
			t.Fatalf("Run returned early: %v", err)
		case <-timeout:
			t.Fatalf("acked only %v", acked)
		}
	}
	for _, id := range []string{"env-mention-01", "env-message-01", "env-message-02", "env-mention-02", "env-mention-03", "env-im-01", "env-im-05"} {
		if !acked[id] {
			t.Errorf("envelope %s not acked", id)
		}
	}

	var inbound []chat.Inbound
	for range 3 {
		select {
		case m := <-got:
			inbound = append(inbound, m)
		case <-timeout:
			t.Fatalf("handler got only %+v", inbound)
		}
	}
	ids := map[string]bool{}
	for _, m := range inbound {
		ids[m.EventID] = true
		if m.EventID == "Ev0MENTION03" && (len(m.Links) != 1 || m.Links[0].Problem != chat.LinkOK) {
			t.Errorf("links = %+v, want one to the bot's workspace", m.Links)
		}
	}
	if !ids["Ev0MENTION01"] || !ids["Ev0MENTION02"] || !ids["Ev0MENTION03"] {
		t.Errorf("handler got %+v, want the three mentions", inbound)
	}
	select {
	case m := <-got:
		t.Errorf("unexpected delivery %+v", m)
	case <-time.After(100 * time.Millisecond):
	}

	if req := s.only(t, "/api/apps.connections.open"); req.token != testAppToken {
		t.Errorf("apps.connections.open used %q, want the app token", req.token)
	}

	close(release)
	cancel()
	select {
	case err := <-runErr:
		if err != nil {
			t.Errorf("Run = %v after cancel, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run didn't return after cancel")
	}
}

func TestListReplies(t *testing.T) {
	s := newStubSlack(t, nil)
	// Slack puts the root first on every page, before oldest or not.
	root := `{"type":"message","user":"U0ALICE","text":"deploy failed","ts":"1764396000.000100","thread_ts":"1764396000.000100"}`
	s.pages = map[string]map[string]string{"conversations.replies": {
		"": `{"ok":true,"has_more":true,"response_metadata":{"next_cursor":"p2"},"messages":[` + root + `,
			{"type":"message","user":"U0BOB","text":"seen already","ts":"1764396100.000100","thread_ts":"1764396000.000100"},
			{"type":"message","user":"U0BOB","text":"log attached","ts":"1764396200.000100","thread_ts":"1764396000.000100"},
			{"type":"message","subtype":"channel_join","user":"U0CAROL","text":"<@U0CAROL> has joined","ts":"1764396250.000100"},
			{"type":"message","subtype":"bot_message","bot_id":"B0SIBOT","user":"U0SIBOT","text":"It's the cache.","ts":"1764396300.000100","thread_ts":"1764396000.000100"}]}`,
		"p2": `{"ok":true,"has_more":false,"messages":[` + root + `,
			{"type":"message","subtype":"bot_message","bot_id":"B0OTHER","text":"build #12 red","ts":"1764396400.000100","thread_ts":"1764396000.000100"}]}`,
	}}
	c := s.client(t, Config{})
	c.botUserID, c.botID = testBotUserID, "B0SIBOT"

	got, err := c.ListReplies(context.Background(), "C0GENERAL", "1764396000.000100", "1764396100.000100", "1764396500.000100")
	if err != nil {
		t.Fatal(err)
	}
	want := []chat.Message{
		{TS: "1764396200.000100", UserID: "U0BOB", Text: "log attached"},
		{TS: "1764396300.000100", UserID: "U0SIBOT", BotID: "B0SIBOT", Text: "It's the cache.", Self: true},
		{TS: "1764396400.000100", BotID: "B0OTHER", Text: "build #12 red"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("message %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	var reqs []recorded
	for _, r := range s.requests() {
		if r.path == "/api/conversations.replies" {
			reqs = append(reqs, r)
		}
	}
	if len(reqs) != 2 || reqs[1].form.Get("cursor") != "p2" {
		t.Fatalf("requests = %+v, want two pages", reqs)
	}
	for key, want := range map[string]string{
		"channel": "C0GENERAL", "ts": "1764396000.000100",
		"oldest": "1764396100.000100", "latest": "1764396500.000100", "limit": "200",
	} {
		if got := reqs[0].form.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if reqs[0].token != testBotToken {
		t.Errorf("token = %q, want the bot token", reqs[0].token)
	}
}

func TestListRepliesError(t *testing.T) {
	s := newStubSlack(t, map[string]string{"conversations.replies": `{"ok":false,"error":"missing_scope","needed":"channels:history"}`})
	c := s.client(t, Config{})
	if _, err := c.ListReplies(context.Background(), "C1", "1.0", "", ""); err == nil || !strings.Contains(err.Error(), "missing_scope") {
		t.Errorf("err = %v", err)
	}
}

func TestRunAuthFailure(t *testing.T) {
	s := newStubSlack(t, map[string]string{"auth.test": `{"ok":false,"error":"invalid_auth"}`})
	c := s.client(t, Config{})
	err := c.Run(context.Background(), func(context.Context, chat.Inbound) {})
	if err == nil || !strings.Contains(err.Error(), "invalid_auth") {
		t.Errorf("err = %v", err)
	}
}

func TestVerify(t *testing.T) {
	s := newStubSlack(t, map[string]string{
		"auth.test": authTestJSON,
		"bots.info": `{"ok":true,"bot":{"id":"B0SIBOT","name":"sibot","app_id":"A0SIBOT","user_id":"U0SIBOT"}}`,
	})
	c := s.client(t, Config{})
	got, err := c.Verify(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := chat.Identity{
		TeamID: "T0SANDBOX", TeamName: "Sandbox", TeamDomain: "sandbox",
		BotUserID: "U0SIBOT", BotUserName: "sibot", BotID: "B0SIBOT", AppID: "A0SIBOT",
	}
	if got != want {
		t.Errorf("Verify = %+v, want %+v", got, want)
	}
	tokens := map[string]string{}
	for _, r := range s.requests() {
		tokens[r.path] = r.token
	}
	if tokens["/api/auth.test"] != testBotToken || tokens["/api/bots.info"] != testBotToken || tokens["/api/apps.connections.open"] != testAppToken {
		t.Errorf("tokens by method = %v", tokens)
	}
}

func TestVerifyBadToken(t *testing.T) {
	s := newStubSlack(t, map[string]string{"auth.test": `{"ok":false,"error":"invalid_auth"}`})
	if _, err := s.client(t, Config{}).Verify(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid_auth") {
		t.Errorf("err = %v, want invalid_auth", err)
	}
}

func TestGetUserMissingScope(t *testing.T) {
	s := newStubSlack(t, map[string]string{"users.info": `{"ok":false,"error":"missing_scope","needed":"users:read"}`})
	_, err := s.client(t, Config{}).GetUser(context.Background(), "U0ALICE")
	if want := "slack users.info U0ALICE: missing_scope (needed: users:read)"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}
