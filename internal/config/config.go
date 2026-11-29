// Package config reads config.yaml. Secrets (API keys, Slack tokens) never go
// here: they come from the environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/noi/sibot/internal/strictyaml"
)

type Config struct {
	// DBPath is the SQLite database.
	DBPath string `yaml:"db_path"`
	// Agent picks the definition files: agents/<Agent>.md and
	// environments/<Agent>.yaml under Dir. It is also the key of the
	// provision record, so `run` uses the agent that provision made from them.
	Agent string `yaml:"agent"`
	// AllowedChannels are the only channels the bot answers in. Empty means
	// it answers nowhere.
	AllowedChannels []Channel `yaml:"allowed_channels"`
	// AllowedUsers, when not empty, limits who the bot answers to. Empty
	// means everyone who can post in an allowed channel.
	AllowedUsers []string `yaml:"allowed_users"`
	// DM is who may talk to the bot in a 1:1 direct message.
	DM DM `yaml:"dm"`
	// ThreadIdleArchive is how long a thread stays quiet before its session
	// is archived.
	ThreadIdleArchive time.Duration `yaml:"thread_idle_archive"`
	// Dir is the directory of the config file. Relative paths in the file,
	// and the agents/ and environments/ directories, are resolved against it
	// so sibot behaves the same whatever the working directory.
	Dir string `yaml:"-"`
}

type Channel struct {
	ID   string `yaml:"id"`
	Mode Mode   `yaml:"mode"`
}

// DM is off unless Enabled, and even then answers only AllowedUsers: unlike
// the top-level allowed_users, an empty list means no one, because a DM
// bypasses allowed_channels and nothing else would limit who uses the bot.
type DM struct {
	Enabled      bool     `yaml:"enabled"`
	AllowedUsers []string `yaml:"allowed_users"`
}

// Users are the users whose DMs the bot answers.
func (d DM) Users() []string {
	if !d.Enabled {
		return nil
	}
	return d.AllowedUsers
}

// Mode is how the bot holds sessions in a channel.
type Mode string

// ModeThread gives each Slack thread its own session. It is the only mode
// so far; the field exists so a channel-wide mode can be added later.
const ModeThread Mode = "thread"

const (
	DefaultDBPath            = "sibot.db"
	DefaultAgent             = "assistant"
	DefaultThreadIdleArchive = 72 * time.Hour
	// minThreadIdleArchive catches a unit typo like "72s".
	minThreadIdleArchive = time.Minute
)

// Default is the configuration for a directory without a config file. It
// allows no channels, so the bot answers no one.
func Default(dir string) Config {
	c := Config{Dir: dir}
	c.fill()
	return c
}

// Load reads the config file at path. A missing file is an error that
// matches os.ErrNotExist.
func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	var c Config
	if err := strictyaml.Unmarshal(raw, &c); err != nil {
		return Config{}, fmt.Errorf("config: %s: %w", path, err)
	}
	c.Dir = filepath.Dir(path)
	c.fill()
	if err := c.validate(); err != nil {
		return Config{}, fmt.Errorf("config: %s: %w", path, err)
	}
	return c, nil
}

func (c *Config) fill() {
	if c.DBPath == "" {
		c.DBPath = DefaultDBPath
	}
	if c.Agent == "" {
		c.Agent = DefaultAgent
	}
	if !filepath.IsAbs(c.DBPath) {
		c.DBPath = filepath.Join(c.Dir, c.DBPath)
	}
	if c.ThreadIdleArchive == 0 {
		c.ThreadIdleArchive = DefaultThreadIdleArchive
	}
	for i := range c.AllowedChannels {
		if c.AllowedChannels[i].Mode == "" {
			c.AllowedChannels[i].Mode = ModeThread
		}
	}
}

func (c *Config) validate() error {
	if c.Agent != filepath.Base(c.Agent) {
		return fmt.Errorf("agent %q must be a name, not a path", c.Agent)
	}
	if c.ThreadIdleArchive < minThreadIdleArchive {
		return fmt.Errorf("thread_idle_archive %s is shorter than %s", c.ThreadIdleArchive, minThreadIdleArchive)
	}
	seen := map[string]bool{}
	for _, ch := range c.AllowedChannels {
		switch {
		case ch.ID == "":
			return errors.New("allowed_channels: an entry has no id")
		case seen[ch.ID]:
			return fmt.Errorf("allowed_channels: %s is listed twice", ch.ID)
		case ch.Mode != ModeThread:
			return fmt.Errorf("allowed_channels: %s: unknown mode %q (only %q is supported)", ch.ID, ch.Mode, ModeThread)
		}
		seen[ch.ID] = true
	}
	for _, u := range c.AllowedUsers {
		if u == "" {
			return errors.New("allowed_users: empty user ID")
		}
	}
	for _, u := range c.DM.AllowedUsers {
		if u == "" {
			return errors.New("dm.allowed_users: empty user ID")
		}
	}
	return nil
}
