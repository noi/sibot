// Package config reads config.yaml. Secrets (API keys, Slack tokens) never go
// here: they come from the environment.
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/noi/sibot/internal/strictyaml"
)

type Config struct {
	// DBPath is the SQLite database.
	DBPath string `yaml:"db_path"`
	// Agent picks the definition files: agents/<Agent>.md and
	// environments/<Agent>.yaml under Dir. It is also the key of the
	// provision record, so `run` uses the agent that provision made from them.
	Agent string `yaml:"agent"`
	// Dir is the directory of the config file. Relative paths in the file,
	// and the agents/ and environments/ directories, are resolved against it
	// so sibot behaves the same whatever the working directory.
	Dir string `yaml:"-"`
}

const (
	DefaultDBPath = "sibot.db"
	DefaultAgent  = "assistant"
)

// Default is the configuration for a directory without a config file.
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
	if c.Agent != filepath.Base(c.Agent) {
		return Config{}, fmt.Errorf("config: %s: agent %q must be a name, not a path", path, c.Agent)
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
}
