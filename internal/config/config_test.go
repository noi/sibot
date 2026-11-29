package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/noi/sibot/internal/config"
)

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad(t *testing.T) {
	path := write(t, "db_path: data/bot.db\nagent: helper\n")
	dir := filepath.Dir(path)
	got, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := config.Config{DBPath: filepath.Join(dir, "data", "bot.db"), Agent: "helper", Dir: dir}
	if got != want {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

func TestLoadDefaults(t *testing.T) {
	for _, content := range []string{"", "# only a comment\n"} {
		path := write(t, content)
		got, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if want := config.Default(filepath.Dir(path)); got != want {
			t.Errorf("Load(%q) = %+v, want %+v", content, got, want)
		}
	}
	if got := config.Default("x"); got.DBPath != filepath.Join("x", "sibot.db") || got.Agent != "assistant" {
		t.Errorf("Default = %+v", got)
	}
}

func TestLoadAbsoluteDBPath(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "elsewhere.db")
	got, err := config.Load(write(t, "db_path: "+abs+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.DBPath != abs {
		t.Errorf("DBPath = %q, want %q", got.DBPath, abs)
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := config.Load(filepath.Join(t.TempDir(), "missing.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: err = %v, want ErrNotExist", err)
	}
	for _, content := range []string{"db_paht: x\n", "agent: ../x\n", "agent: [x\n"} {
		if _, err := config.Load(write(t, content)); err == nil {
			t.Errorf("Load(%q): no error", content)
		}
	}
}
