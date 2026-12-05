package admin

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	agentfake "github.com/noi/sibot/internal/client/agent/fake"
	"github.com/noi/sibot/internal/client/chat"
	chatfake "github.com/noi/sibot/internal/client/chat/fake"
	"github.com/noi/sibot/internal/client/repo"
	repofake "github.com/noi/sibot/internal/client/repo/fake"
	"github.com/noi/sibot/internal/fleet"
	"github.com/noi/sibot/internal/iap"
	"github.com/noi/sibot/internal/iap/iaptest"
	"github.com/noi/sibot/internal/manage"
	"github.com/noi/sibot/internal/repos"
	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/sqlite"
)

type harness struct {
	t   *testing.T
	srv *httptest.Server
	st  store.Store
	ag  *agentfake.Client
	now time.Time
	gh  *repofake.Client
	// verifyErr makes every token check fail.
	verifyErr error

	mu sync.Mutex
	// chats are the Slack clients made so far, by bot token.
	chats map[string]*chatfake.Client
}

func (h *harness) chat(botToken string) *chatfake.Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.chats[botToken]
	if !ok {
		c = chatfake.New()
		h.chats[botToken] = c
	}
	return c
}

func newHarness(t *testing.T, opts ...func(*Config)) *harness {
	t.Helper()
	key, _ := secret.Parse(secret.Generate())
	st, err := sqlite.Open(context.Background(), sqlite.Config{Path: sqlite.Memory, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := &harness{t: t, st: st, ag: agentfake.New(), now: time.Now(), gh: repofake.New(), chats: map[string]*chatfake.Client{}}
	cfg := Config{
		Store: st, Manage: manage.New(st, h.ag, h.ag, nil), Repos: repos.New(st, h.gh, h.ag, slog.New(slog.DiscardHandler)),
		Agent: h.ag, StopWait: 2 * time.Second, Now: func() time.Time { return h.clock() },
		NewChat: func(tok store.SlackTokens) (chat.Client, error) {
			c := h.chat(tok.BotToken)
			c.SetIdentity(chat.Identity{TeamID: "T1", TeamName: "Sandbox", TeamDomain: "sandbox", BotUserID: "U0BOT", BotUserName: "bot", AppID: "A-" + strings.TrimPrefix(tok.BotToken, "xoxb-")}, h.verifyErr)
			return c, nil
		},
		Logger: slog.New(slog.DiscardHandler),
	}
	for _, o := range opts {
		o(&cfg)
	}
	s := New(cfg)
	h.srv = httptest.NewServer(s)
	t.Cleanup(h.srv.Close)
	return h
}

func (h *harness) clock() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}

func (h *harness) advance(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = h.now.Add(d)
}

// report saves a status as the fleet would. The store stamps it with the
// real time, which the harness's clock starts at.
func (h *harness) report(id string, s store.RunState, msg string) {
	h.t.Helper()
	if err := h.st.SaveBotStatus(context.Background(), id, store.BotStatus{State: s, Message: msg, Since: time.Now()}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) req(method, path string, body any, hdr map[string]string) (int, string) {
	h.t.Helper()
	var r io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		r = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, r)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if hdr["Host"] != "" {
		req.Host = hdr["Host"]
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out)
}

func (h *harness) do(method, path string, body any) (int, string) {
	h.t.Helper()
	return h.req(method, path, body, nil)
}

func (h *harness) create(name string) string {
	h.t.Helper()
	code, body := h.do("POST", "/api/bots", map[string]any{
		"name": name, "model": "claude-opus-5-5", "tools": []string{"bash"}, "prompt": "Be brief.",
		"channels": []map[string]string{{"id": "C0GENERAL", "name": "general"}},
		"slack":    map[string]string{"botToken": "xoxb-" + name, "appToken": "xapp-" + name},
	})
	if code != http.StatusCreated {
		h.t.Fatalf("create %s: %d %s", name, code, body)
	}
	var b struct{ ID string }
	_ = json.Unmarshal([]byte(body), &b)
	return b.ID
}

func TestCheckAddr(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:8484", "[::1]:8484", "localhost:8484", "127.0.0.2:1"} {
		if err := CheckAddr(ok); err != nil {
			t.Errorf("CheckAddr(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"0.0.0.0:8484", ":8484", "192.168.1.2:8484", "example.com:80", "8484"} {
		if err := CheckAddr(bad); err == nil {
			t.Errorf("CheckAddr(%q): no error", bad)
		}
	}
}

func TestRequestChecks(t *testing.T) {
	h := newHarness(t)
	for name, tt := range map[string]struct {
		method string
		hdr    map[string]string
		want   int
	}{
		"rebinding host":    {"GET", map[string]string{"Host": "evil.example:8484"}, http.StatusForbidden},
		"other origin":      {"PUT", map[string]string{"Origin": "http://evil.example"}, http.StatusForbidden},
		"cross site":        {"PUT", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		"form post":         {"PUT", map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, http.StatusForbidden},
		"plain read":        {"GET", nil, http.StatusOK},
		"same-origin write": {"PUT", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusOK},
	} {
		var body any
		if tt.method == "PUT" {
			body = map[string]string{"threadIdleArchive": "72h", "defaultModel": "claude-opus-5-5"}
		}
		if code, out := h.req(tt.method, "/api/settings", body, tt.hdr); code != tt.want {
			t.Errorf("%s: %d %s, want %d", name, code, out, tt.want)
		}
	}
}

func TestCreateBot(t *testing.T) {
	h := newHarness(t)
	id := h.create("alpha")
	code, body := h.do("GET", "/api/bots/"+id, nil)
	if code != http.StatusOK {
		t.Fatalf("get: %d %s", code, body)
	}
	for _, want := range []string{`"complete":true`, `"status":"stopped"`, `"teamId":"T1"`, `"botTokenSet":true`,
		`"type":"limited"`, `"allowedHosts":[]`, `"enabled":false`, `"prompt":"Be brief."`, `"id":"C0GENERAL"`,
		`"channelScope":"listed"`, `"userScope":"all"`} {
		if !strings.Contains(body, want) {
			t.Errorf("bot JSON lacks %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, "xoxb-") || strings.Contains(body, "xapp-") {
		t.Error("a token is in the response")
	}

	// The same Slack app can't back two bots, and nothing is made for the second.
	agents := h.ag.AgentCount()
	code, body = h.do("POST", "/api/bots", map[string]any{
		"name": "beta", "model": "m", "slack": map[string]string{"botToken": "xoxb-alpha", "appToken": "xapp-alpha"},
	})
	if code != http.StatusConflict || h.ag.AgentCount() != agents {
		t.Errorf("same app: %d %s, %d agents", code, body, h.ag.AgentCount())
	}
	_, body = h.do("POST", "/api/slack/verify", map[string]string{"botToken": "xoxb-alpha", "appToken": "xapp-alpha"})
	if !strings.Contains(body, `"ok":false`) || !strings.Contains(body, "alpha") {
		t.Errorf("verify a taken app: %s", body)
	}

	h.verifyErr = errors.New("invalid_auth")
	code, body = h.do("POST", "/api/bots", map[string]any{
		"name": "gamma", "model": "m", "slack": map[string]string{"botToken": "xoxb-gamma", "appToken": "xapp-gamma"},
	})
	if code != http.StatusBadRequest || !strings.Contains(body, "invalid_auth") || h.ag.AgentCount() != agents {
		t.Errorf("bad tokens: %d %s", code, body)
	}

	h.verifyErr = nil
	code, body = h.do("POST", "/api/bots", map[string]any{
		"name": "delta", "model": "m", "channelScope": "all", "userScope": "listed",
		"slack": map[string]string{"botToken": "xoxb-delta", "appToken": "xapp-delta"},
	})
	if code != http.StatusCreated || !strings.Contains(body, `"channelScope":"all"`) || !strings.Contains(body, `"userScope":"listed"`) {
		t.Errorf("create with scopes: %d %s", code, body)
	}
	agents = h.ag.AgentCount()
	code, body = h.do("POST", "/api/bots", map[string]any{
		"name": "eps", "model": "m", "channelScope": "some",
		"slack": map[string]string{"botToken": "xoxb-eps", "appToken": "xapp-eps"},
	})
	if code != http.StatusBadRequest || h.ag.AgentCount() != agents {
		t.Errorf("unknown scope: %d %s", code, body)
	}

	code, body = h.do("POST", "/api/bots", map[string]any{"name": "x", "unknown": 1})
	if code != http.StatusBadRequest {
		t.Errorf("unknown field: %d %s", code, body)
	}
}

// The directory lists what the bot's Slack app sees, and reuses it for a
// while: users.list is rate limited tightly.
func TestSlackDirectory(t *testing.T) {
	h := newHarness(t)
	id := h.create("alpha")
	c := h.chat("xoxb-alpha")
	c.SetConversation(chat.Conversation{ID: "C0GENERAL", Name: "general", IsMember: true})
	c.SetConversation(chat.Conversation{ID: "G0OPS", Name: "ops", IsPrivate: true, IsMember: true})
	c.SetConversation(chat.Conversation{ID: "C0OTHER", Name: "other"})
	c.SetUser(chat.User{ID: "U0ALICE", Name: "alice", DisplayName: "Alice"})
	c.SetUser(chat.User{ID: "U0HELPER", Name: "helper", IsBot: true})

	code, body := h.do("GET", "/api/bots/"+id+"/slack/channels", nil)
	want := `{"channels":[{"id":"C0GENERAL","name":"general","isPrivate":false},{"id":"G0OPS","name":"ops","isPrivate":true}],"includesPrivate":true}`
	if code != http.StatusOK || strings.TrimSpace(body) != want {
		t.Errorf("channels: %d %s", code, body)
	}
	code, body = h.do("GET", "/api/bots/"+id+"/slack/users", nil)
	if code != http.StatusOK || strings.TrimSpace(body) != `[{"id":"U0ALICE","name":"alice","displayName":"Alice"}]` {
		t.Errorf("users: %d %s", code, body)
	}

	calls := c.DirectoryCalls()
	c.SetConversation(chat.Conversation{ID: "C0NEW", Name: "new", IsMember: true})
	h.do("GET", "/api/bots/"+id+"/slack/channels", nil)
	// Too fresh to list again, even when asked.
	h.do("GET", "/api/bots/"+id+"/slack/channels?reload=true", nil)
	if c.DirectoryCalls() != calls {
		t.Errorf("listed again within the cache's lifetime: %d calls, want %d", c.DirectoryCalls(), calls)
	}
	// New tokens drop what the old ones listed.
	if code, body := h.do("PUT", "/api/bots/"+id+"/slack", map[string]string{"botToken": "xoxb-alpha", "appToken": "xapp-alpha"}); code != http.StatusOK {
		t.Fatalf("tokens: %d %s", code, body)
	}
	if _, body := h.do("GET", "/api/bots/"+id+"/slack/channels", nil); !strings.Contains(body, "C0NEW") {
		t.Errorf("after new tokens: %s", body)
	}

	c.SetDirectoryErr(errors.New("ratelimited"))
	if code, body := h.do("GET", "/api/bots/"+id+"/slack/users", nil); code == http.StatusOK || !strings.Contains(body, "ratelimited") {
		t.Errorf("failed listing: %d %s", code, body)
	}
	if code, _ := h.do("GET", "/api/bots/"+id+"/slack/channels", nil); code != http.StatusOK {
		t.Errorf("cached channels while Slack fails: %d", code)
	}
	if code, _ := h.do("GET", "/api/bots/"+store.NewBotID()+"/slack/users", nil); code != http.StatusNotFound {
		t.Errorf("missing bot: %d", code)
	}
}

func TestDirectoryCache(t *testing.T) {
	now := time.Unix(0, 0)
	d := newDirectory()
	d.now = func() time.Time { return now }
	calls := 0
	fetch := func(context.Context) (int, error) { calls++; return calls, nil }
	get := func(reload bool) int {
		v, err := cached(d, context.Background(), "b1", "users", reload, fetch)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if get(false) != 1 || get(true) != 1 {
		t.Error("refetched within the minimum age")
	}
	now = now.Add(directoryMinAge)
	if get(false) != 1 {
		t.Error("refetched within the TTL without a reload")
	}
	if get(true) != 2 {
		t.Error("reload after the minimum age didn't refetch")
	}
	now = now.Add(directoryTTL)
	if get(false) != 3 {
		t.Error("didn't refetch after the TTL")
	}
	d.forget("b1")
	if get(false) != 4 {
		t.Error("didn't refetch after forget")
	}
}

func TestEditBot(t *testing.T) {
	h := newHarness(t)
	id := h.create("alpha")

	code, body := h.do("PATCH", "/api/bots/"+id, map[string]any{"description": "helps", "threadIdleArchive": "30m"})
	if code != http.StatusOK || !strings.Contains(body, `"threadIdleArchive":"30m"`) || !strings.Contains(body, `"description":"helps"`) {
		t.Errorf("patch: %d %s", code, body)
	}
	if code, _ := h.do("PATCH", "/api/bots/"+id, map[string]any{"threadIdleArchive": "30s"}); code != http.StatusBadRequest {
		t.Errorf("idle 30s: %d", code)
	}
	if code, body := h.do("PATCH", "/api/bots/"+id, map[string]any{"threadIdleArchive": ""}); code != http.StatusOK || !strings.Contains(body, `"threadIdleArchive":null`) {
		t.Errorf("inherit: %d %s", code, body)
	}

	code, body = h.do("POST", "/api/bots/"+id+"/agent/versions", map[string]any{"model": "claude-sonnet-5-5", "tools": []string{"bash"}, "prompt": "v2", "summary": "s", "baseVersion": 1})
	if code != http.StatusOK || !strings.Contains(body, `"version":2`) {
		t.Errorf("save version: %d %s", code, body)
	}
	code, body = h.do("POST", "/api/bots/"+id+"/agent/versions", map[string]any{"model": "m", "prompt": "v3", "baseVersion": 1})
	if code != http.StatusConflict {
		t.Errorf("stale save: %d %s", code, body)
	}
	if code, body := h.do("PUT", "/api/bots/"+id+"/agent/pin", map[string]any{"version": 1}); code != http.StatusOK || !strings.Contains(body, `"pinnedVersion":1`) {
		t.Errorf("pin: %d %s", code, body)
	}

	code, body = h.do("PUT", "/api/bots/"+id+"/environment/networking", map[string]any{"type": "limited", "allowedHosts": []string{"https://x.com"}})
	if code != http.StatusBadRequest {
		t.Errorf("bad host: %d %s", code, body)
	}
	code, body = h.do("PUT", "/api/bots/"+id+"/environment/networking", map[string]any{"type": "limited", "allowedHosts": []string{"api.github.com"}})
	if code != http.StatusOK || !strings.Contains(body, `"allowedHosts":["api.github.com"]`) {
		t.Errorf("networking: %d %s", code, body)
	}

	code, body = h.do("PUT", "/api/bots/"+id+"/memory", map[string]any{"enabled": true, "access": "read_only", "instructions": "notes"})
	if code != http.StatusOK || !strings.Contains(body, `"access":"read_only"`) {
		t.Errorf("memory: %d %s", code, body)
	}
	if code, _ := h.do("PUT", "/api/bots/"+id+"/channels", map[string]any{"scope": "listed", "channels": []map[string]string{{"id": "not-a-channel"}}}); code != http.StatusBadRequest {
		t.Errorf("bad channel: %d", code)
	}
	if code, _ := h.do("PUT", "/api/bots/"+id+"/channels", map[string]any{"channels": []map[string]string{}}); code != http.StatusBadRequest {
		t.Errorf("channels without a scope: %d", code)
	}
	if code, body := h.do("PUT", "/api/bots/"+id+"/channels", map[string]any{"scope": "all", "channels": []map[string]string{}}); code != http.StatusOK || !strings.Contains(body, `"channelScope":"all","channels":[]`) {
		t.Errorf("all channels: %d %s", code, body)
	}
	if code, body := h.do("PUT", "/api/bots/"+id+"/users", map[string]any{"scope": "listed", "users": []map[string]string{{"id": "U0ALICE", "name": "alice"}}}); code != http.StatusOK || !strings.Contains(body, `"userScope":"listed","users":[{"id":"U0ALICE"`) {
		t.Errorf("users: %d %s", code, body)
	}
	if code, _ := h.do("PUT", "/api/bots/"+id+"/users", map[string]any{"scope": "some", "users": []map[string]string{}}); code != http.StatusBadRequest {
		t.Errorf("unknown scope: %d", code)
	}
}

// Starting and stopping only save Enabled; the status shown is what the
// fleet, in this process or another, reports back through the store.
func TestStartStopDelete(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := h.create("alpha")
	if code, body := h.do("POST", "/api/bots/"+id+"/start", map[string]any{}); code != http.StatusOK || !strings.Contains(body, `"status":"starting"`) {
		t.Errorf("start: %d %s", code, body)
	}
	if b, _ := h.st.GetBot(ctx, id); !b.Enabled {
		t.Error("not enabled after start")
	}
	h.report(id, store.Running, "")
	if _, body := h.do("GET", "/api/status", nil); !strings.Contains(body, `"id":"`+id+`","enabled":true,"status":"running"`) {
		t.Errorf("status: %s", body)
	}
	h.report(id, store.Failed, "invalid_auth")
	if _, body := h.do("GET", "/api/bots/"+id, nil); !strings.Contains(body, `"status":"error","statusMessage":"invalid_auth"`) {
		t.Errorf("failed bot: %s", body)
	}
	// A fleet that stopped reporting doesn't leave the bot shown running.
	h.report(id, store.Running, "")
	h.advance(fleet.StatusStale + time.Second)
	if _, body := h.do("GET", "/api/status", nil); !strings.Contains(body, `"status":"starting","statusMessage":"no report from the bot service`) {
		t.Errorf("stale status: %s", body)
	}
	if code, body := h.do("POST", "/api/bots/"+id+"/stop", map[string]any{}); code != http.StatusOK || !strings.Contains(body, `"status":"stopped"`) {
		t.Errorf("stop: %d %s", code, body)
	}
	if b, _ := h.st.GetBot(ctx, id); b.Enabled {
		t.Error("enabled after stop")
	}

	b, _ := h.st.GetBot(context.Background(), id)
	if code, _ := h.do("DELETE", "/api/bots/"+id+"?deleteMemory=true", nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if _, _, exists := h.ag.MemoryStore(b.MemoryStoreID); exists {
		t.Error("memory store not deleted")
	}
	if code, _ := h.do("GET", "/api/bots/"+id, nil); code != http.StatusNotFound {
		t.Errorf("get after delete: %d", code)
	}
}

func TestThreads(t *testing.T) {
	h := newHarness(t)
	id := h.create("alpha")
	ctx := context.Background()
	sess, _ := h.ag.CreateSession(ctx, agent.CreateSessionInput{})
	k := store.ThreadKey{TeamID: "T1", ChannelID: "C0GENERAL", RootTS: "1.1"}
	if _, err := h.st.Bot(id).CreateThread(ctx, k, sess.ID, "U0ALICE"); err != nil {
		t.Fatal(err)
	}
	_, body := h.do("GET", "/api/threads", nil)
	if !strings.Contains(body, `"status":"active"`) || !strings.Contains(body, `"botId":"`+id+`"`) {
		t.Errorf("threads: %s", body)
	}
	if code, _ := h.do("POST", "/api/threads/"+string(sess.ID)+"/archive", map[string]any{}); code != http.StatusNoContent {
		t.Fatalf("archive: %d", code)
	}
	if s, _ := h.ag.GetSession(ctx, sess.ID); s.Status != agent.StatusArchived {
		t.Errorf("session %s", s.Status)
	}
	if th, _ := h.st.Bot(id).GetThread(ctx, k); !th.Archived() {
		t.Error("thread not marked archived")
	}
	if code, _ := h.do("GET", "/api/threads?limit=0", nil); code != http.StatusBadRequest {
		t.Errorf("limit 0: %d", code)
	}
}

func TestSettings(t *testing.T) {
	h := newHarness(t)
	_, body := h.do("GET", "/api/settings", nil)
	if !strings.Contains(body, `"threadIdleArchive":"3d"`) || !strings.Contains(body, `"defaultModel":"claude-opus-5-5"`) {
		t.Errorf("defaults: %s", body)
	}
	if code, body := h.do("PUT", "/api/settings", map[string]string{"threadIdleArchive": "90m", "defaultModel": "claude-sonnet-5-5"}); code != http.StatusOK || !strings.Contains(body, `"90m"`) {
		t.Errorf("save: %d %s", code, body)
	}
	_, body = h.do("GET", "/api/defaults", nil)
	for _, want := range []string{`"model":"claude-sonnet-5-5"`, `"languages":["en","ja"]`, `"fixedPrompts":{"en":"## Messages from Slack`, `"ja":"## Slack からのメッセージ`} {
		if !strings.Contains(body, want) {
			t.Errorf("defaults lack %s: %.300s", want, body)
		}
	}
}

// A bot's prompt language is set when it is made and changed by a save.
func TestPromptLanguage(t *testing.T) {
	h := newHarness(t)
	code, body := h.do("POST", "/api/bots", map[string]any{
		"name": "nihongo", "model": "m", "prompt": "短く。", "language": "ja",
		"slack": map[string]string{"botToken": "xoxb-nihongo", "appToken": "xapp-nihongo"},
	})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	for _, want := range []string{`"language":"ja"`, `"fixedLanguage":"ja"`, `"fixedPrompt":"## Slack からのメッセージ`, `"prompt":"短く。"`} {
		if !strings.Contains(body, want) {
			t.Errorf("bot lacks %s", want)
		}
	}
	var b struct{ ID string }
	_ = json.Unmarshal([]byte(body), &b)
	code, body = h.do("POST", "/api/bots/"+b.ID+"/agent/versions", map[string]any{"model": "m", "prompt": "短く。", "summary": "English rules", "baseVersion": 1, "language": "en"})
	if code != http.StatusOK || !strings.Contains(body, `"version":2`) {
		t.Fatalf("save: %d %s", code, body)
	}
	if _, body := h.do("GET", "/api/bots/"+b.ID, nil); !strings.Contains(body, `"language":"en"`) || !strings.Contains(body, `"fixedPrompt":"## Messages from Slack`) {
		t.Errorf("after the change: %.400s", body)
	}
	if code, _ := h.do("POST", "/api/bots/"+b.ID+"/agent/versions", map[string]any{"model": "m", "baseVersion": 2, "language": "fr"}); code != http.StatusBadRequest {
		t.Errorf("unknown language: %d", code)
	}
}

func TestDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{"1m": time.Minute, "90m": 90 * time.Minute, "72h": 72 * time.Hour, "7d": 7 * 24 * time.Hour} {
		got, err := parseDuration(in)
		if err != nil || got != want {
			t.Errorf("parseDuration(%q) = %v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "0m", "1.5h", "72", "1w", "-1h"} {
		if _, err := parseDuration(bad); err == nil {
			t.Errorf("parseDuration(%q): no error", bad)
		}
	}
	for d, want := range map[time.Duration]string{90 * time.Minute: "90m", 72 * time.Hour: "3d", 5 * time.Hour: "5h"} {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestServesUI(t *testing.T) {
	ui := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>sibot</title>")}}
	s := New(Config{UI: ui, Logger: slog.New(slog.DiscardHandler)})
	for path, want := range map[string]string{"/": "<title>sibot</title>", "/api/nope": "no such API endpoint"} {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest("GET", "http://127.0.0.1"+path, nil))
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("GET %s: %d %q, want %q", path, rec.Code, rec.Body.String(), want)
		}
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("POST", "http://127.0.0.1/", strings.NewReader("{}")))
	if rec.Code != http.StatusForbidden && rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d", rec.Code)
	}
	if rec.Header().Get("Content-Security-Policy") == "" || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Error("security headers missing")
	}

	rec = httptest.NewRecorder()
	New(Config{Logger: slog.New(slog.DiscardHandler)}).ServeHTTP(rec, httptest.NewRequest("GET", "http://127.0.0.1/", nil))
	if !strings.Contains(rec.Body.String(), "npm run build") {
		t.Errorf("without a UI: %q", rec.Body.String())
	}
}

func testKey(t *testing.T) string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
}

func TestGitHub(t *testing.T) {
	h := newHarness(t)
	key := testKey(t)
	h.gh.AddApp(42, "sibot-acme", []byte(key),
		repo.Installation{ID: 7, Account: "acme", AccountType: "Organization", Contents: repo.Write, Repositories: []string{"acme/web"}})

	if code, body := h.do("GET", "/api/github/app", nil); code != http.StatusOK || strings.TrimSpace(body) != "null" {
		t.Errorf("no App: %d %s", code, body)
	}
	id := h.create("alpha")
	repos := map[string]any{"repositories": []map[string]any{
		{"id": "r1", "fullName": "acme/web", "installationId": 7, "permission": "write", "checkout": map[string]string{"type": "branch", "name": "main"}, "mountPath": ""},
	}}
	if code, body := h.do("PUT", "/api/bots/"+id+"/repositories", repos); code != http.StatusBadRequest {
		t.Errorf("repositories without an App: %d %s", code, body)
	}
	if code, body := h.do("PUT", "/api/github/app/key", map[string]any{"privateKey": key}); code != http.StatusNotFound {
		t.Errorf("replace the key of no App: %d %s", code, body)
	}

	if code, body := h.do("PUT", "/api/github/app", map[string]any{"appId": 42, "privateKey": "nope"}); code != http.StatusBadRequest {
		t.Errorf("not a key: %d %s", code, body)
	}
	if code, body := h.do("PUT", "/api/github/app", map[string]any{"appId": 42, "privateKey": testKey(t)}); code != http.StatusBadRequest {
		t.Errorf("another App's key: %d %s", code, body)
	}
	code, body := h.do("PUT", "/api/github/app", map[string]any{"appId": 42, "privateKey": key})
	if code != http.StatusOK || !strings.Contains(body, `"repositories":["acme/web"]`) || strings.Contains(body, "PRIVATE KEY") {
		t.Fatalf("register: %d %s", code, body)
	}
	if code, body := h.do("PUT", "/api/github/app/key", map[string]any{"privateKey": key}); code != http.StatusOK {
		t.Errorf("replace key: %d %s", code, body)
	}

	code, body = h.do("PUT", "/api/bots/"+id+"/repositories", repos)
	if code != http.StatusOK || !strings.Contains(body, `"fullName":"acme/web"`) || !strings.Contains(body, `"name":"main"`) {
		t.Fatalf("set repositories: %d %s", code, body)
	}
	bad := map[string]any{"repositories": []map[string]any{
		{"id": "r1", "fullName": "acme/private", "installationId": 7, "permission": "read", "checkout": nil, "mountPath": ""},
	}}
	if code, body := h.do("PUT", "/api/bots/"+id+"/repositories", bad); code != http.StatusBadRequest {
		t.Errorf("repository the App can't reach: %d %s", code, body)
	}
	other := testKey(t)
	h.gh.AddApp(43, "sibot-other", []byte(other))
	if code, body := h.do("PUT", "/api/github/app", map[string]any{"appId": 43, "privateKey": other}); code != http.StatusConflict {
		t.Errorf("replace an App in use: %d %s", code, body)
	}
	if code, body := h.do("DELETE", "/api/github/app", nil); code != http.StatusConflict {
		t.Errorf("remove an App in use: %d %s", code, body)
	}
	if _, body := h.do("GET", "/api/github/app", nil); !strings.Contains(body, `"slug":"sibot-acme"`) {
		t.Errorf("get: %s", body)
	}

	if code, body := h.do("PUT", "/api/bots/"+id+"/repositories", map[string]any{"repositories": []any{}}); code != http.StatusOK {
		t.Fatalf("clear repositories: %d %s", code, body)
	}
	if code, body := h.do("PUT", "/api/github/app", map[string]any{"appId": 43, "privateKey": other}); code != http.StatusOK || !strings.Contains(body, `"slug":"sibot-other"`) {
		t.Errorf("replace an unused App: %d %s", code, body)
	}
	if code, body := h.do("DELETE", "/api/github/app", nil); code != http.StatusNoContent {
		t.Errorf("remove: %d %s", code, body)
	}
}

// Over the Events API a bot needs a signing secret instead of an app-level
// token, and the admin UI is told where Slack should send events.
func TestHTTPEventsTokens(t *testing.T) {
	h := newHarness(t, func(c *Config) {
		c.Slack = SlackSetup{Transport: HTTPEvents, EventsURL: "https://bot.example.run.app/slack/events"}
	})
	ctx := context.Background()
	if _, body := h.do("GET", "/api/defaults", nil); !strings.Contains(body, `"slack":{"transport":"http","eventsUrl":"https://bot.example.run.app/slack/events"}`) {
		t.Errorf("defaults: %s", body)
	}
	newBot := func(slack map[string]string) (int, string) {
		return h.do("POST", "/api/bots", map[string]any{
			"name": "alpha", "model": "claude-opus-5-5", "tools": []string{"bash"}, "prompt": "Be brief.", "slack": slack,
		})
	}
	if code, body := newBot(map[string]string{"botToken": "xoxb-alpha", "appToken": "xapp-alpha"}); code != http.StatusBadRequest || !strings.Contains(body, "signing secret is required") {
		t.Errorf("without a signing secret: %d %s", code, body)
	}
	code, body := newBot(map[string]string{"botToken": "xoxb-alpha", "signingSecret": "secret1"})
	if code != http.StatusCreated || !strings.Contains(body, `"appTokenSet":false,"signingSecretSet":true`) {
		t.Fatalf("with a signing secret: %d %s", code, body)
	}
	var b struct{ ID string }
	_ = json.Unmarshal([]byte(body), &b)
	if tok, _ := h.st.GetSlackTokens(ctx, b.ID); tok != (store.SlackTokens{BotToken: "xoxb-alpha", SigningSecret: "secret1"}) {
		t.Errorf("saved %+v", tok)
	}
	// A new bot token alone keeps the saved signing secret.
	if code, body := h.do("PUT", "/api/bots/"+b.ID+"/slack", map[string]string{"botToken": "xoxb-alpha"}); code != http.StatusOK {
		t.Fatalf("new bot token: %d %s", code, body)
	}
	if tok, _ := h.st.GetSlackTokens(ctx, b.ID); tok.SigningSecret != "secret1" {
		t.Errorf("signing secret after a new bot token: %+v", tok)
	}
	if code, body := h.do("PUT", "/api/bots/"+b.ID+"/slack", map[string]string{"botToken": "xoxb-alpha", "signingSecret": "secret2", "appToken": "xapp-alpha"}); code != http.StatusOK || !strings.Contains(body, `"appTokenSet":true,"signingSecretSet":true`) {
		t.Errorf("all three: %d %s", code, body)
	}
}

// Socket Mode, the default, needs the app-level token; an existing bot can
// keep its saved one.
func TestSocketModeTokens(t *testing.T) {
	h := newHarness(t)
	if _, body := h.do("GET", "/api/defaults", nil); !strings.Contains(body, `"slack":{"transport":"socket","eventsUrl":""}`) {
		t.Errorf("defaults: %s", body)
	}
	if code, body := h.do("POST", "/api/slack/verify", map[string]string{"botToken": "xoxb-alpha", "signingSecret": "s"}); code != http.StatusOK || !strings.Contains(body, "app-level token is required") {
		t.Errorf("verify without an app token: %d %s", code, body)
	}
	id := h.create("alpha")
	if code, body := h.do("PUT", "/api/bots/"+id+"/slack", map[string]string{"botToken": "xoxb-alpha"}); code != http.StatusOK {
		t.Errorf("new bot token alone: %d %s", code, body)
	}
}

// Behind IAP every request needs IAP's assertion for this service and a
// run.app Host; the user it names reaches the handlers.
func TestIAP(t *testing.T) {
	const aud = "/projects/1/locations/r/services/sibot-admin"
	proxy := iaptest.New(t)
	var seen []string
	var seenMu sync.Mutex
	h := newHarness(t, func(c *Config) {
		c.IAP = proxy.Verifier(aud)
		c.Authorize = func(r *http.Request, _ Action) error {
			u, ok := UserFrom(r.Context())
			if !ok {
				return errors.New("no user")
			}
			seenMu.Lock()
			seen = append(seen, u.Email)
			seenMu.Unlock()
			return nil
		}
	})
	const host = "sibot-admin-123.asia-northeast1.run.app"
	ok := map[string]string{"Host": host, iap.Header: proxy.Assertion(aud, "alice@example.com")}
	if code, body := h.req("GET", "/api/settings", nil, ok); code != http.StatusOK {
		t.Errorf("through IAP: %d %s", code, body)
	}
	seenMu.Lock()
	if len(seen) != 1 || seen[0] != "alice@example.com" {
		t.Errorf("Authorize saw %v", seen)
	}
	seenMu.Unlock()
	if code, body := h.req("PUT", "/api/settings", map[string]string{"threadIdleArchive": "2h", "defaultModel": "m"}, map[string]string{"Host": host, iap.Header: ok[iap.Header], "Origin": "https://" + host}); code != http.StatusOK {
		t.Errorf("a change through IAP: %d %s", code, body)
	}
	for name, hdr := range map[string]map[string]string{
		"no assertion":        {"Host": host},
		"another service's":   {"Host": host, iap.Header: proxy.Assertion("/projects/1/locations/r/services/other", "alice@example.com")},
		"forged":              {"Host": host, iap.Header: iaptest.New(t).Assertion(aud, "mallory@example.com")},
		"loopback, no IAP":    {},
		"loopback with a JWT": {iap.Header: ok[iap.Header]},
		"another host":        {"Host": "evil.example.com", iap.Header: ok[iap.Header]},
	} {
		code, _ := h.req("GET", "/api/settings", nil, hdr)
		if code != http.StatusUnauthorized && code != http.StatusForbidden {
			t.Errorf("%s: %d, want 401 or 403", name, code)
		}
	}
	if code, _ := h.req("PUT", "/api/settings", map[string]string{"threadIdleArchive": "2h", "defaultModel": "m"}, map[string]string{"Host": host, iap.Header: ok[iap.Header], "Origin": "https://evil.example.com"}); code != http.StatusForbidden {
		t.Errorf("cross-origin change through IAP: %d", code)
	}
}
