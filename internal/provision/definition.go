package provision

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/strictyaml"
)

// Definition is one agent and its environment, read from
// agents/<Name>.md and environments/<Name>.yaml.
type Definition struct {
	// Name is the file stem and the store key, not the name on the API.
	Name        string
	Agent       agent.AgentDef
	Environment agent.EnvironmentDef
	// The hashes cover the parsed definitions, not the file bytes: editing a
	// comment or reformatting the YAML shouldn't make a new agent version, and
	// a change in how sibot builds the request (say, a new default) should,
	// even if the files are untouched. The two are separate so provision can
	// tell which side changed.
	AgentHash       string
	EnvironmentHash string
}

// Load reads the definition files for name under dir.
func Load(dir, name string) (Definition, error) {
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") {
		return Definition{}, fmt.Errorf("provision: invalid definition name %q", name)
	}
	agentPath := filepath.Join(dir, "agents", name+".md")
	envPath := filepath.Join(dir, "environments", name+".yaml")

	raw, err := os.ReadFile(agentPath)
	if err != nil {
		return Definition{}, fmt.Errorf("provision: %w", err)
	}
	ag, err := parseAgent(raw)
	if err != nil {
		return Definition{}, fmt.Errorf("provision: %s: %w", agentPath, err)
	}

	raw, err = os.ReadFile(envPath)
	if err != nil {
		return Definition{}, fmt.Errorf("provision: %w", err)
	}
	env, err := parseEnvironment(raw)
	if err != nil {
		return Definition{}, fmt.Errorf("provision: %s: %w", envPath, err)
	}

	return Definition{
		Name:            name,
		Agent:           ag,
		Environment:     env,
		AgentHash:       hashJSON(ag),
		EnvironmentHash: hashJSON(env),
	}, nil
}

type agentFrontMatter struct {
	Name  string   `yaml:"name"`
	Model string   `yaml:"model"`
	Tools []string `yaml:"tools"`
}

// parseAgent reads a Markdown file whose YAML front matter, between two
// "---" lines, holds the settings and whose body is the system prompt.
func parseAgent(raw []byte) (agent.AgentDef, error) {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return agent.AgentDef{}, errors.New(`front matter missing: the file must start with a "---" line`)
	}
	var front, body string
	if strings.HasPrefix(rest, "---\n") {
		body = rest[len("---\n"):]
	} else {
		front, body, ok = strings.Cut(rest, "\n---\n")
		if !ok {
			return agent.AgentDef{}, errors.New(`front matter not closed: add a "---" line after it`)
		}
	}

	var fm agentFrontMatter
	if err := strictyaml.Unmarshal([]byte(front), &fm); err != nil {
		return agent.AgentDef{}, fmt.Errorf("front matter: %w", err)
	}
	if fm.Name == "" {
		return agent.AgentDef{}, errors.New("front matter: name is required")
	}
	if fm.Model == "" {
		return agent.AgentDef{}, errors.New("front matter: model is required")
	}
	system := strings.TrimSpace(body)
	if system == "" {
		return agent.AgentDef{}, errors.New("system prompt (the body after the front matter) is empty")
	}

	def := agent.AgentDef{Name: fm.Name, Model: fm.Model, System: system}
	seen := map[string]bool{}
	for _, name := range fm.Tools {
		if name == "" {
			return agent.AgentDef{}, errors.New("front matter: empty tool name")
		}
		if seen[name] {
			return agent.AgentDef{}, fmt.Errorf("front matter: tool %q listed twice", name)
		}
		seen[name] = true
		// There is no approval UI, and an always_ask tool would stall the
		// session waiting for one, so the file has no way to ask for it.
		def.Tools = append(def.Tools, agent.Tool{Name: name, Permission: agent.AlwaysAllow})
	}
	return def, nil
}

type environmentFile struct {
	Name string `yaml:"name"`
	// Config stays untyped: it goes to the API as JSON without sibot
	// interpreting it, since its shape may change during the beta.
	Config map[string]any `yaml:"config"`
}

func parseEnvironment(raw []byte) (agent.EnvironmentDef, error) {
	var f environmentFile
	if err := strictyaml.Unmarshal(raw, &f); err != nil {
		return agent.EnvironmentDef{}, err
	}
	if f.Name == "" {
		return agent.EnvironmentDef{}, errors.New("name is required")
	}
	if len(f.Config) == 0 {
		return agent.EnvironmentDef{}, errors.New("config is required")
	}
	// encoding/json sorts map keys, so equal configs hash the same.
	cfg, err := json.Marshal(f.Config)
	if err != nil {
		return agent.EnvironmentDef{}, fmt.Errorf("config: %w", err)
	}
	return agent.EnvironmentDef{Name: f.Name, Config: cfg}, nil
}

func hashJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		// Only fields of known types reach here; parseEnvironment has already
		// marshaled the config once.
		panic(fmt.Sprintf("provision: hash %T: %v", v, err))
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
