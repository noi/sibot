package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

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
	want := config.Config{
		DBPath: filepath.Join(dir, "data", "bot.db"), Agent: "helper", Dir: dir,
		ThreadIdleArchive: config.DefaultThreadIdleArchive,
	}
	if !reflect.DeepEqual(got, want) {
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
		if want := config.Default(filepath.Dir(path)); !reflect.DeepEqual(got, want) {
			t.Errorf("Load(%q) = %+v, want %+v", content, got, want)
		}
	}
	if got := config.Default("x"); got.DBPath != filepath.Join("x", "sibot.db") || got.Agent != "assistant" ||
		got.AllowedChannels != nil || got.ThreadIdleArchive != 72*time.Hour {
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
	for _, content := range []string{
		"db_paht: x\n",
		"agent: ../x\n",
		"agent: [x\n",
		"allowed_channels: [C1]\n", // entries are mappings
		"allowed_channels: [{id: C1, mod: thread}]\n",
		"allowed_channels: [{id: C1, mode: bot}]\n",
		"allowed_channels: [{mode: thread}]\n",
		"allowed_channels: [{id: C1}, {id: C1}]\n",
		"allowed_users: ['']\n",
		"dm: {enabled: true, allowed_users: ['']}\n",
		"dm: {enabled: true, users: [U1]}\n",
		"dm: true\n",
		"thread_idle_archive: 72\n",
		"thread_idle_archive: 30s\n",
		"thread_idle_archive: -1h\n",
	} {
		if _, err := config.Load(write(t, content)); err == nil {
			t.Errorf("Load(%q): no error", content)
		}
	}
}

func TestLoadBotSettings(t *testing.T) {
	got, err := config.Load(write(t, `
allowed_channels:
  - id: C1
  - id: C2
    mode: thread
allowed_users: [U1, U2]
thread_idle_archive: 24h
`))
	if err != nil {
		t.Fatal(err)
	}
	wantCh := []config.Channel{{ID: "C1", Mode: config.ModeThread}, {ID: "C2", Mode: config.ModeThread}}
	if !reflect.DeepEqual(got.AllowedChannels, wantCh) {
		t.Errorf("AllowedChannels = %+v", got.AllowedChannels)
	}
	if !reflect.DeepEqual(got.AllowedUsers, []string{"U1", "U2"}) {
		t.Errorf("AllowedUsers = %v", got.AllowedUsers)
	}
	if got.ThreadIdleArchive != 24*time.Hour {
		t.Errorf("ThreadIdleArchive = %s", got.ThreadIdleArchive)
	}
}

func TestLoadDM(t *testing.T) {
	for _, tt := range []struct {
		content string
		want    []string
	}{
		{"", nil},
		{"allowed_users: [U1]\n", nil},
		{"dm: {allowed_users: [U1]}\n", nil},
		{"dm: {enabled: true}\n", nil},
		{"dm: {enabled: true, allowed_users: []}\n", []string{}},
		{"dm: {enabled: true, allowed_users: [U1, U2]}\n", []string{"U1", "U2"}},
	} {
		got, err := config.Load(write(t, tt.content))
		if err != nil {
			t.Fatalf("Load(%q): %v", tt.content, err)
		}
		if users := got.DM.Users(); len(users) != len(tt.want) || len(tt.want) > 0 && !reflect.DeepEqual(users, tt.want) {
			t.Errorf("Load(%q): DM.Users() = %v, want %v", tt.content, users, tt.want)
		}
	}
}
