package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/admin"
	"github.com/noi/sibot/internal/bot"
	agentfake "github.com/noi/sibot/internal/client/agent/fake"
	"github.com/noi/sibot/internal/client/chat"
	chatfake "github.com/noi/sibot/internal/client/chat/fake"
	"github.com/noi/sibot/internal/client/chat/slack"
	repofake "github.com/noi/sibot/internal/client/repo/fake"
	"github.com/noi/sibot/internal/fleet"
	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/sqlite"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestRunRefuses(t *testing.T) {
	ctx := context.Background()
	key := secret.Generate()
	db := filepath.Join(t.TempDir(), "sibot.db")
	for name, tt := range map[string]struct {
		args []string
		env  map[string]string
		want string
	}{
		"public address": {[]string{"-admin-addr", "0.0.0.0:8484"}, map[string]string{"ANTHROPIC_API_KEY": "k", secret.EnvKey: key}, "isn't loopback"},
		"no master key":  {nil, map[string]string{"ANTHROPIC_API_KEY": "k"}, "sibot keygen"},
	} {
		tt.env["SIBOT_DB"] = db
		err := run(ctx, append([]string{"run"}, tt.args...), io.Discard, env(tt.env))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want one mentioning %q", name, err, tt.want)
		}
	}
	if err := run(ctx, []string{"provision"}, io.Discard, env(nil)); err == nil || !strings.Contains(err.Error(), "admin UI") {
		t.Errorf("provision: err = %v", err)
	}
}

func TestParseFlags(t *testing.T) {
	f, err := parseFlags("run", nil, env(map[string]string{"SIBOT_DB": "/data/sibot.db", "SIBOT_ADMIN_ADDR": "[::1]:9000"}))
	if err != nil || f.db != "/data/sibot.db" || f.adminAddr != "[::1]:9000" {
		t.Errorf("from env: %+v, %v", f, err)
	}
	f, err = parseFlags("admin", []string{"-db", "x.db"}, env(map[string]string{"SIBOT_DB": "/data/sibot.db"}))
	if err != nil || f.db != "x.db" || f.adminAddr != defaultAdminAddr {
		t.Errorf("flag over env: %+v, %v", f, err)
	}
	f, err = parseFlags("bot", nil, env(map[string]string{"SIBOT_ADMIN_ADDR": "0.0.0.0:1"}))
	if err != nil || f.adminAddr != "" || f.db != defaultDB {
		t.Errorf("bot: %+v, %v", f, err)
	}
	if _, err := parseFlags("bot", []string{"-admin-addr", "127.0.0.1:1"}, env(nil)); err == nil {
		t.Error("bot with -admin-addr: no error")
	}
	if _, err := parseFlags("admin", []string{"-admin-addr", "0.0.0.0:1"}, env(nil)); err == nil {
		t.Error("admin on a public address: no error")
	}
}

type e2e struct {
	t    *testing.T
	base string
	ag   *agentfake.Client

	mu    sync.Mutex
	chats map[string]*chatfake.Client
}

func (e *e2e) do(method, path string, body any) (int, []byte) {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		r = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, e.base+path, r)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func (e *e2e) chat(botToken string) *chatfake.Client {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.chats[botToken]
}

// A bot made, started and stopped through the admin API answers a mention
// in its channel.
func TestServe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	key, _ := secret.Parse(secret.Generate())
	st, err := sqlite.Open(ctx, sqlite.Config{Path: filepath.Join(t.TempDir(), "sibot.db"), Key: key, Exclusive: true, WatchInterval: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	lease, err := st.AcquireLease(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	e := &e2e{t: t, base: "http://" + ln.Addr().String(), ag: agentfake.New(), chats: map[string]*chatfake.Client{}}
	newChat := func(tok store.SlackTokens) (chat.Client, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if c, ok := e.chats[tok.BotToken]; ok {
			return c, nil
		}
		c := chatfake.New()
		c.SetIdentity(chat.Identity{TeamID: "T1", TeamName: "Sandbox", TeamDomain: "sandbox", BotUserID: "U0BOT", BotUserName: "alpha", AppID: "A-" + tok.BotToken}, nil)
		e.chats[tok.BotToken] = c
		return c, nil
	}
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, deps{store: st, api: e.ag, agent: e.ag, github: repofake.New(), newChat: newChat, listener: ln, log: slog.New(slog.DiscardHandler),
			fleet: func(c *fleet.Config) { c.Bot = func(b *bot.Config) { b.UpdateInterval = time.Millisecond } }}, lease)
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	}()

	code, body := e.do("POST", "/api/bots", map[string]any{
		"name": "alpha", "model": "claude-opus-5-5", "tools": []string{"bash"}, "prompt": "Be brief.",
		"channels": []map[string]string{{"id": "C0GENERAL", "name": "general"}},
		"slack":    map[string]string{"botToken": "xoxb-alpha", "appToken": "xapp-alpha"},
	})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	var b struct {
		ID, Status string
		Complete   bool
	}
	_ = json.Unmarshal(body, &b)
	if !b.Complete || b.Status != "stopped" {
		t.Fatalf("created bot: %s", body)
	}

	if code, body := e.do("POST", "/api/bots/"+b.ID+"/start", map[string]any{}); code != http.StatusOK {
		t.Fatalf("start: %d %s", code, body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, body := e.do("GET", "/api/bots/"+b.ID, nil)
		if strings.Contains(string(body), `"status":"running"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not running: %s", body)
		}
		time.Sleep(5 * time.Millisecond)
	}
	dctx, dcancel := context.WithTimeout(ctx, 5*time.Second)
	defer dcancel()
	if err := e.chat("xoxb-alpha").Deliver(dctx, chat.Inbound{EventID: "Ev1", TeamID: "T1", ChannelID: "C0GENERAL", TS: "1.1", UserID: "U1", Text: "<@U0BOT> hi"}); err != nil {
		t.Fatal(err)
	}
	for len(e.ag.Turns()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no turn")
		}
		time.Sleep(5 * time.Millisecond)
	}
	_, body = e.do("GET", "/api/threads?botId="+b.ID, nil)
	if !strings.Contains(string(body), `"startedBy":"U1"`) {
		t.Errorf("threads: %s", body)
	}

	if code, body := e.do("POST", "/api/bots/"+b.ID+"/stop", map[string]any{}); code != http.StatusOK || !strings.Contains(string(body), `"status":"stopped"`) {
		t.Errorf("stop: %d %s", code, body)
	}
	if code, body := e.do("DELETE", "/api/bots/"+b.ID, nil); code != http.StatusNoContent {
		t.Errorf("delete: %d %s", code, body)
	}
}

// The bot service waits while another process holds the lease (the old
// revision during a deploy), then runs the bots saved in the store.
func TestRunBotsWaitsForLease(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	key, _ := secret.Parse(secret.Generate())
	path := filepath.Join(t.TempDir(), "sibot.db")
	other, err := sqlite.Open(ctx, sqlite.Config{Path: path, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	held, err := other.AcquireLease(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, err := sqlite.Open(ctx, sqlite.Config{Path: path, Key: key, WatchInterval: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	b, err := st.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: "alpha", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSlack(ctx, b.ID, store.SlackApp{AppID: "A1"}, store.SlackTokens{BotToken: "xoxb-1", AppToken: "xapp-1"}); err != nil {
		t.Fatal(err)
	}

	var (
		mu    sync.Mutex
		chats int
	)
	newChat := func(store.SlackTokens) (chat.Client, error) {
		mu.Lock()
		defer mu.Unlock()
		chats++
		return chatfake.New(), nil
	}
	ag := agentfake.New()
	done := make(chan error, 1)
	go func() {
		done <- runBots(ctx, deps{store: st, api: ag, agent: ag, github: repofake.New(), newChat: newChat, log: slog.New(slog.DiscardHandler), leaseRetry: 10 * time.Millisecond})
	}()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	early := chats
	mu.Unlock()
	if early != 0 {
		t.Fatalf("ran a bot without the lease (%d connections)", early)
	}

	if err := held.Release(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		sts, _ := st.ListBotStatus(ctx)
		if sts[b.ID].State == store.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("bot not running after the lease was released: %+v", sts)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := other.AcquireLease(ctx); !errors.Is(err, store.ErrLocked) {
		t.Errorf("the lease is free while the bots run: err = %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("runBots: %v", err)
	}
	if sts, _ := st.ListBotStatus(context.Background()); sts[b.ID].State != store.Stopped {
		t.Errorf("status after stopping = %+v", sts[b.ID])
	}
}

func TestParseFlagsTransport(t *testing.T) {
	f, err := parseFlags("run", nil, env(map[string]string{"SIBOT_SLACK_TRANSPORT": "http", "SIBOT_PUBLIC_URL": "https://bot.example.com/"}))
	if err != nil || f.transport != admin.HTTPEvents || f.slackAddr != defaultSlackAddr || f.publicURL != "https://bot.example.com" {
		t.Errorf("run over http: %+v, %v", f, err)
	}
	f, err = parseFlags("bot", []string{"-slack-addr", ":9999"}, env(map[string]string{"SIBOT_SLACK_TRANSPORT": "http", "SIBOT_PUBLIC_URL": "not checked by bot"}))
	if err != nil || f.slackAddr != ":9999" || f.publicURL != "" {
		t.Errorf("bot over http: %+v, %v", f, err)
	}
	f, err = parseFlags("admin", nil, env(map[string]string{"SIBOT_SLACK_TRANSPORT": "http"}))
	if err != nil || f.slackAddr != "" {
		t.Errorf("admin over http: %+v, %v", f, err)
	}
	f, err = parseFlags("run", nil, env(nil))
	if err != nil || f.transport != admin.SocketMode || f.slackAddr != "" {
		t.Errorf("default: %+v, %v", f, err)
	}
	if _, err := parseFlags("run", []string{"-slack-addr", ":1"}, env(nil)); err == nil {
		t.Error("-slack-addr with Socket Mode: no error")
	}
	for _, bad := range []map[string]string{
		{"SIBOT_SLACK_TRANSPORT": "webhook"},
		{"SIBOT_SLACK_TRANSPORT": "http", "SIBOT_PUBLIC_URL": "http://bot.example.com"},
		{"SIBOT_SLACK_TRANSPORT": "http", "SIBOT_PUBLIC_URL": "bot.example.com"},
	} {
		if _, err := parseFlags("admin", nil, env(bad)); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
}

func TestParseFlagsCloudRun(t *testing.T) {
	cloud := map[string]string{"K_SERVICE": "sibot-admin", "PORT": "8080", "SIBOT_IAP_AUDIENCE": "/projects/1/locations/r/services/sibot-admin"}
	f, err := parseFlags("admin", nil, env(cloud))
	if err != nil || f.adminAddr != ":8080" || f.iapAudience != cloud["SIBOT_IAP_AUDIENCE"] {
		t.Errorf("admin: %+v, %v", f, err)
	}
	f, err = parseFlags("bot", nil, env(map[string]string{"K_SERVICE": "sibot-bot", "PORT": "8080", "SIBOT_SLACK_TRANSPORT": "http"}))
	if err != nil || f.slackAddr != ":8080" || f.adminAddr != "" {
		t.Errorf("bot: %+v, %v", f, err)
	}
	// Socket Mode still listens, for Cloud Run's health check.
	if f, err := parseFlags("bot", nil, env(map[string]string{"K_SERVICE": "sibot-bot", "PORT": "8080"})); err != nil || f.slackAddr != ":8080" {
		t.Errorf("bot over Socket Mode: %+v, %v", f, err)
	}
	for name, e := range map[string]map[string]string{
		"admin without an audience": {"K_SERVICE": "sibot-admin", "PORT": "8080"},
		"no PORT":                   {"K_SERVICE": "sibot-admin", "SIBOT_IAP_AUDIENCE": "/projects/1/locations/r/services/s"},
	} {
		if _, err := parseFlags("admin", nil, env(e)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := parseFlags("run", nil, env(cloud)); err == nil {
		t.Error("run on Cloud Run: no error")
	}
	if _, err := parseFlags("admin", []string{"-admin-addr", "0.0.0.0:1"}, env(cloud)); err == nil {
		t.Error("-admin-addr on Cloud Run: no error")
	}
}

// The Slack listener answers Slack and nothing else: not the admin API.
func TestSlackListenerServesOnlyEvents(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- serveSlack(ctx, deps{slackEvents: slack.NewEvents(slog.New(slog.DiscardHandler)), slackListener: ln, log: slog.New(slog.DiscardHandler)})
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	base := "http://" + ln.Addr().String()
	res, err := http.Post(base+"/slack/events", "application/json", strings.NewReader(`{"type":"url_verification","challenge":"abc123"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || string(body) != "abc123" {
		t.Errorf("url_verification: %d %q", res.StatusCode, body)
	}
	res, err = http.Get(base + "/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("GET /health: %d", res.StatusCode)
	}
	for _, path := range []string{"/api/bots", "/", "/api/settings"} {
		res, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", path, res.StatusCode)
		}
	}
}

func TestClaudeConfig(t *testing.T) {
	wif := map[string]string{"K_SERVICE": "sibot-bot", "ANTHROPIC_FEDERATION_RULE_ID": "fdrl_x", "ANTHROPIC_ORGANIZATION_ID": "org", "ANTHROPIC_WORKSPACE_ID": "wrkspc_x"}
	c, err := claudeConfig(env(wif))
	if err != nil || c.Federation == nil || c.Federation.RuleID != "fdrl_x" || c.Federation.WorkspaceID != "wrkspc_x" || c.APIKey != "" {
		t.Errorf("Cloud Run with a rule: %+v, %v", c, err)
	}
	if _, err := claudeConfig(env(map[string]string{"K_SERVICE": "sibot-bot", "ANTHROPIC_FEDERATION_RULE_ID": "fdrl_x"})); err == nil || !strings.Contains(err.Error(), "ANTHROPIC_ORGANIZATION_ID") {
		t.Errorf("a rule without an organization: err = %v", err)
	}
	// Anything else is the SDK's to find, the API key first.
	for name, extra := range map[string]map[string]string{
		"an API key":   {"ANTHROPIC_API_KEY": "sk-ant-x"},
		"a token file": {"ANTHROPIC_IDENTITY_TOKEN_FILE": "/var/run/token"},
		"no rule":      {"ANTHROPIC_FEDERATION_RULE_ID": ""},
	} {
		e := map[string]string{}
		for k, v := range wif {
			e[k] = v
		}
		for k, v := range extra {
			e[k] = v
		}
		if c, err := claudeConfig(env(e)); err != nil || c.Federation != nil || c.APIKey != "" {
			t.Errorf("%s: %+v, %v", name, c, err)
		}
	}
	// Off Cloud Run (sibot admin on a laptop) the token comes from
	// Application Default Credentials, which must impersonate a service
	// account.
	local := map[string]string{"ANTHROPIC_FEDERATION_RULE_ID": "fdrl_x", "ANTHROPIC_ORGANIZATION_ID": "org"}
	c, err = claudeConfig(env(local))
	if err != nil || c.Federation == nil || c.Federation.RuleID != "fdrl_x" {
		t.Fatalf("not on Cloud Run: %+v, %v", c, err)
	}
	adc := filepath.Join(t.TempDir(), "adc.json")
	if err := os.WriteFile(adc, []byte(`{"type":"authorized_user","client_id":"c","client_secret":"s","refresh_token":"r"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adc)
	if _, err := c.Federation.IdentityToken(context.Background()); err == nil || !strings.Contains(err.Error(), "--impersonate-service-account") {
		t.Errorf("ADC without impersonation: err = %v", err)
	}
	// On Cloud Run it is asked of the metadata server with Anthropic's
	// audience.
	var asked string
	md := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query().Get("audience") + " " + r.URL.Query().Get("format")
		_, _ = io.WriteString(w, "id.token")
	}))
	defer md.Close()
	wif["GCE_METADATA_HOST"] = strings.TrimPrefix(md.URL, "http://")
	c, _ = claudeConfig(env(wif))
	if tok, err := c.Federation.IdentityToken(context.Background()); err != nil || tok != "id.token" || asked != "https://api.anthropic.com full" {
		t.Errorf("identity token = %q, %v; asked for %q", tok, err, asked)
	}
}

func TestKeygen(t *testing.T) {
	var out bytes.Buffer
	if err := keygen(nil, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := secret.Parse(out.String()); err != nil {
		t.Errorf("printed key doesn't parse: %v", err)
	}

	path := filepath.Join(t.TempDir(), "master.key")
	if err := keygen([]string{"-o", path}, io.Discard); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
	first, _ := os.ReadFile(path)
	if err := keygen([]string{"-o", path}, io.Discard); err == nil {
		t.Error("keygen over an existing file: no error")
	}
	if again, _ := os.ReadFile(path); !bytes.Equal(first, again) {
		t.Error("existing key file was changed")
	}
}
