package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noi/sibot/internal/client/agent/fake"
	"github.com/noi/sibot/internal/config"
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

	if err := runBot(ctx, cfg); !errors.Is(err, errNotImplemented) {
		t.Errorf("run after provision: err = %v, want errNotImplemented", err)
	}
}

func TestParseFlags(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg, err := parseFlags("run", nil)
	if err != nil || cfg != config.Default(".") {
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
