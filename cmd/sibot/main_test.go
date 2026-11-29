package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/agent/fake"
	"github.com/noi/sibot/internal/client/chat"
	chatfake "github.com/noi/sibot/internal/client/chat/fake"
	"github.com/noi/sibot/internal/config"
	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
)

// repoConfig points at the repository's own definition files, with the
// database in a temp dir.
func repoConfig(t *testing.T) config.Config {
	t.Helper()
	cfg := config.Default(filepath.Join("..", ".."))
	cfg.DBPath = filepath.Join(t.TempDir(), "sibot.db")
	return cfg
}

func TestRunBeforeProvision(t *testing.T) {
	err := runBot(context.Background(), repoConfig(t))
	if err == nil || !strings.Contains(err.Error(), `run "sibot provision" first`) {
		t.Errorf("err = %v", err)
	}
}

func TestProvisionThenRun(t *testing.T) {
	ctx := context.Background()
	cfg := repoConfig(t)
	api := fake.New()

	var out bytes.Buffer
	if err := runProvision(ctx, cfg, api, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "agent sibot-assistant (agent_") || strings.Count(out.String(), ": created") != 2 {
		t.Errorf("output:\n%s", out.String())
	}

	out.Reset()
	if err := runProvision(ctx, cfg, api, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), ": unchanged") != 2 {
		t.Errorf("second run output:\n%s", out.String())
	}

	t.Setenv("ANTHROPIC_API_KEY", "")
	if err := runBot(ctx, cfg); err == nil || !strings.Contains(err.Error(), "ANTHROPIC_API_KEY") {
		t.Errorf("run without API key: err = %v", err)
	}
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	t.Setenv("SLACK_BOT_TOKEN", "xapp-swapped")
	t.Setenv("SLACK_APP_TOKEN", "xoxb-swapped")
	if err := runBot(ctx, cfg); err == nil || !strings.Contains(err.Error(), "swapped") {
		t.Errorf("run with swapped Slack tokens: err = %v", err)
	}
}

func TestServe(t *testing.T) {
	ctx := context.Background()
	cfg := repoConfig(t)
	cfg.AllowedChannels = []config.Channel{{ID: "C1", Mode: config.ModeThread}}
	api := fake.New()
	if err := runProvision(ctx, cfg, api, io.Discard); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, store.Config{Path: cfg.DBPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	p, err := st.GetProvision(ctx, cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}

	ch := chatfake.New()
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- serve(runCtx, cfg, p, api, ch, st.Bot(""), slog.New(slog.DiscardHandler)) }()
	for _, m := range []chat.Inbound{
		{EventID: "Ev1", TeamID: "T1", ChannelID: "C1", TS: "1.1", UserID: "U1", Text: "hi"},
		{EventID: "Ev2", TeamID: "T1", ChannelID: "C1", TS: "1.2", UserID: "U1", Text: "again"},
	} {
		if err := ch.Deliver(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		ms := ch.Messages()
		if len(ms) == 2 && strings.Contains(ms[0].Content.Markdown+ms[1].Content.Markdown, "hi") &&
			strings.Contains(ms[0].Content.Markdown+ms[1].Content.Markdown, "again") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no reply: %+v", ms)
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	turns := api.Turns()
	if len(turns) != 2 {
		t.Fatalf("turns = %+v", turns)
	}
	for _, turn := range turns {
		s, err := api.GetSession(ctx, turn.Session)
		if err != nil || s.Agent != p.Agent || s.EnvironmentID != p.EnvironmentID {
			t.Errorf("session = %+v, %v; want provisioned agent %+v and environment %s", s, err, p.Agent, p.EnvironmentID)
		}
	}
}

func TestParseFlags(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg, err := parseFlags("run", nil)
	if err != nil || !reflect.DeepEqual(cfg, config.Default(".")) {
		t.Errorf("no config.yaml: %+v, %v", cfg, err)
	}
	if _, err := parseFlags("run", []string{"-config", "missing.yaml"}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("explicit missing config: err = %v", err)
	}
	if _, err := parseFlags("run", []string{"extra"}); err == nil {
		t.Error("extra argument: no error")
	}

	if err := os.WriteFile("config.yaml", []byte("agent: other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if cfg, err := parseFlags("provision", nil); err != nil || cfg.Agent != "other" {
		t.Errorf("default config.yaml: %+v, %v", cfg, err)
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
