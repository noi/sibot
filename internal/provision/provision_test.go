package provision_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/agent/fake"
	"github.com/noi/sibot/internal/provision"
	"github.com/noi/sibot/internal/store"
)

const agentMD = `---
name: sibot-test
model: claude-sonnet-5-5
tools: [bash, web_search]
---
You are a test.
`

const envYAML = `name: sibot-test
config:
  type: cloud
  networking:
    type: unrestricted
`

// writeDefs lays out agents/<name>.md and environments/<name>.yaml in a temp
// dir and returns it.
func writeDefs(t *testing.T, name, md, env string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "agents", name+".md"), md)
	writeFile(t, filepath.Join(dir, "environments", name+".yaml"), env)
	return dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, dir string) provision.Definition {
	t.Helper()
	def, err := provision.Load(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	return def
}

func newEnv(t *testing.T) (*fake.Client, *store.Store, provision.Config) {
	t.Helper()
	s, err := store.Open(context.Background(), store.Config{Path: store.Memory})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	api := fake.New()
	return api, s, provision.Config{API: api, Store: s}
}

func TestLoad(t *testing.T) {
	def := load(t, writeDefs(t, "test", agentMD, envYAML))
	wantAgent := agent.AgentDef{
		Name:   "sibot-test",
		Model:  "claude-sonnet-5-5",
		System: "You are a test.",
		Tools: []agent.Tool{
			{Name: "bash", Permission: agent.AlwaysAllow},
			{Name: "web_search", Permission: agent.AlwaysAllow},
		},
	}
	if !reflect.DeepEqual(def.Agent, wantAgent) {
		t.Errorf("Agent = %#v\nwant %#v", def.Agent, wantAgent)
	}
	if def.Environment.Name != "sibot-test" {
		t.Errorf("Environment.Name = %q", def.Environment.Name)
	}
	var cfg any
	if err := json.Unmarshal(def.Environment.Config, &cfg); err != nil {
		t.Fatal(err)
	}
	wantCfg := map[string]any{"type": "cloud", "networking": map[string]any{"type": "unrestricted"}}
	if !reflect.DeepEqual(cfg, wantCfg) {
		t.Errorf("Environment.Config = %s", def.Environment.Config)
	}
}

func TestLoadRepoDefinitions(t *testing.T) {
	def, err := provision.Load(filepath.Join("..", ".."), "assistant")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(def.Agent.System, "<slack_message>") {
		t.Error("system prompt doesn't mention <slack_message>")
	}
	for _, tool := range def.Agent.Tools {
		if tool.Permission != agent.AlwaysAllow {
			t.Errorf("tool %s: permission %q", tool.Name, tool.Permission)
		}
	}
}

func TestHashIgnoresFormatting(t *testing.T) {
	a := load(t, writeDefs(t, "test", agentMD, envYAML))
	reformatted := "---\r\n# a comment\r\nmodel: claude-sonnet-5-5\r\nname: sibot-test\r\ntools:\r\n  - bash\r\n  - web_search\r\n---\r\n\r\nYou are a test.\r\n\r\n"
	b := load(t, writeDefs(t, "test", reformatted, "# comment\nconfig: {networking: {type: unrestricted}, type: cloud}\nname: sibot-test\n"))
	if a.AgentHash != b.AgentHash {
		t.Error("agent hash changed with formatting only")
	}
	if a.EnvironmentHash != b.EnvironmentHash {
		t.Error("environment hash changed with formatting only")
	}

	c := load(t, writeDefs(t, "test", strings.Replace(agentMD, "a test", "another test", 1), envYAML))
	if c.AgentHash == a.AgentHash {
		t.Error("agent hash unchanged after editing the system prompt")
	}
	if c.EnvironmentHash != a.EnvironmentHash {
		t.Error("environment hash changed with only the agent edited")
	}
}

func TestLoadInvalid(t *testing.T) {
	tests := []struct {
		name, md, env, want string
	}{
		{"no front matter", "You are a test.\n", envYAML, "front matter missing"},
		{"unclosed front matter", "---\nname: x\nmodel: m\nYou are a test.\n", envYAML, "not closed"},
		{"bad front matter YAML", "---\nname: [x\n---\nbody\n", envYAML, "front matter"},
		{"unknown front matter key", "---\nname: x\nmodel: m\nmodle: m\n---\nbody\n", envYAML, "modle"},
		{"missing name", "---\nmodel: m\n---\nbody\n", envYAML, "name is required"},
		{"missing model", "---\nname: x\n---\nbody\n", envYAML, "model is required"},
		{"empty body", "---\nname: x\nmodel: m\n---\n\n", envYAML, "system prompt"},
		{"no front matter fields", "---\n---\nbody\n", envYAML, "name is required"},
		{"duplicate tool", "---\nname: x\nmodel: m\ntools: [bash, bash]\n---\nbody\n", envYAML, "twice"},
		{"tool as object", "---\nname: x\nmodel: m\ntools: [{name: bash}]\n---\nbody\n", envYAML, "front matter"},
		{"bad environment YAML", agentMD, "name: [x\n", "environments"},
		{"unknown environment key", agentMD, envYAML + "confg: {}\n", "confg"},
		{"environment without name", agentMD, "config: {type: cloud}\n", "name is required"},
		{"environment without config", agentMD, "name: x\n", "config is required"},
		{"environment config not a map", agentMD, "name: x\nconfig: cloud\n", "environments"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := provision.Load(writeDefs(t, "test", tt.md, tt.env), "test")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestLoadMissingFile(t *testing.T) {
	dir := writeDefs(t, "test", agentMD, envYAML)
	if _, err := provision.Load(dir, "other"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v, want ErrNotExist", err)
	}
	for _, name := range []string{"", "../test", "a/b", ".hidden"} {
		if _, err := provision.Load(dir, name); err == nil {
			t.Errorf("Load(%q): no error", name)
		}
	}
}

func TestApplyFirstRun(t *testing.T) {
	ctx := context.Background()
	api, s, cfg := newEnv(t)
	def := load(t, writeDefs(t, "test", agentMD, envYAML))

	res, err := provision.Apply(ctx, cfg, def)
	if err != nil {
		t.Fatal(err)
	}
	if res.Environment != provision.Created || res.Agent != provision.Created {
		t.Errorf("actions = %s/%s, want created/created", res.Environment, res.Agent)
	}
	if res.Provision.Agent.Version != 1 || res.Provision.EnvironmentID == "" {
		t.Errorf("Provision = %+v", res.Provision)
	}
	got, err := s.GetProvision(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	if got.Agent != res.Provision.Agent || got.EnvironmentID != res.Provision.EnvironmentID ||
		got.AgentHash != def.AgentHash || got.EnvironmentHash != def.EnvironmentHash {
		t.Errorf("stored %+v, want %+v", got, res.Provision)
	}
	if stored, _, _ := api.Agent(got.Agent.ID); !reflect.DeepEqual(stored, def.Agent) {
		t.Errorf("agent on the API = %+v, want %+v", stored, def.Agent)
	}
}

func TestApplyUnchangedCallsNothing(t *testing.T) {
	ctx := context.Background()
	api, _, cfg := newEnv(t)
	def := load(t, writeDefs(t, "test", agentMD, envYAML))
	first, err := provision.Apply(ctx, cfg, def)
	if err != nil {
		t.Fatal(err)
	}
	before := len(api.ProvisionCalls())

	res, err := provision.Apply(ctx, cfg, def)
	if err != nil {
		t.Fatal(err)
	}
	if res.Environment != provision.Unchanged || res.Agent != provision.Unchanged {
		t.Errorf("actions = %s/%s, want unchanged/unchanged", res.Environment, res.Agent)
	}
	if calls := api.ProvisionCalls()[before:]; len(calls) != 0 {
		t.Errorf("API calls on an unchanged definition: %v", calls)
	}
	if res.Provision != first.Provision {
		t.Errorf("Provision = %+v, want %+v", res.Provision, first.Provision)
	}
}

func TestApplyAgentChangeMakesNewVersion(t *testing.T) {
	ctx := context.Background()
	api, s, cfg := newEnv(t)
	dir := writeDefs(t, "test", agentMD, envYAML)
	first, err := provision.Apply(ctx, cfg, load(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	before := len(api.ProvisionCalls())

	writeFile(t, filepath.Join(dir, "agents", "test.md"), strings.Replace(agentMD, "a test", "a changed test", 1))
	def := load(t, dir)
	res, err := provision.Apply(ctx, cfg, def)
	if err != nil {
		t.Fatal(err)
	}
	if res.Environment != provision.Unchanged || res.Agent != provision.Updated {
		t.Errorf("actions = %s/%s, want unchanged/updated", res.Environment, res.Agent)
	}
	if calls := api.ProvisionCalls()[before:]; !reflect.DeepEqual(calls, []string{"UpdateAgent"}) {
		t.Errorf("API calls = %v, want [UpdateAgent]", calls)
	}
	want := agent.AgentRef{ID: first.Provision.Agent.ID, Version: 2}
	if res.Provision.Agent != want {
		t.Errorf("Agent = %+v, want %+v", res.Provision.Agent, want)
	}
	if got, _ := s.GetProvision(ctx, "test"); got.Agent != want || got.AgentHash != def.AgentHash {
		t.Errorf("stored %+v", got)
	}
	if api.AgentCount() != 1 {
		t.Errorf("AgentCount = %d, want 1", api.AgentCount())
	}
	if stored, _, _ := api.Agent(want.ID); stored.System != "You are a changed test." {
		t.Errorf("System = %q", stored.System)
	}
}

func TestApplyEnvironmentChangeUpdatesInPlace(t *testing.T) {
	ctx := context.Background()
	api, s, cfg := newEnv(t)
	dir := writeDefs(t, "test", agentMD, envYAML)
	first, err := provision.Apply(ctx, cfg, load(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	before := len(api.ProvisionCalls())

	writeFile(t, filepath.Join(dir, "environments", "test.yaml"), strings.Replace(envYAML, "unrestricted", "limited", 1))
	def := load(t, dir)
	res, err := provision.Apply(ctx, cfg, def)
	if err != nil {
		t.Fatal(err)
	}
	if res.Environment != provision.Updated || res.Agent != provision.Unchanged {
		t.Errorf("actions = %s/%s, want updated/unchanged", res.Environment, res.Agent)
	}
	if calls := api.ProvisionCalls()[before:]; !reflect.DeepEqual(calls, []string{"UpdateEnvironment"}) {
		t.Errorf("API calls = %v, want [UpdateEnvironment]", calls)
	}
	if res.Provision.EnvironmentID != first.Provision.EnvironmentID {
		t.Errorf("EnvironmentID = %s, want %s", res.Provision.EnvironmentID, first.Provision.EnvironmentID)
	}
	if got, _ := s.GetProvision(ctx, "test"); got.EnvironmentHash != def.EnvironmentHash {
		t.Error("new environment hash not stored")
	}
}

func TestApplyReusesEnvironmentWithSameName(t *testing.T) {
	ctx := context.Background()
	api, _, cfg := newEnv(t)
	def := load(t, writeDefs(t, "test", agentMD, envYAML))
	existing, err := api.CreateEnvironment(ctx, agent.EnvironmentDef{Name: def.Environment.Name})
	if err != nil {
		t.Fatal(err)
	}

	res, err := provision.Apply(ctx, cfg, def)
	if err != nil {
		t.Fatal(err)
	}
	if res.Environment != provision.Adopted || res.Provision.EnvironmentID != existing.ID {
		t.Errorf("Environment = %s %s, want adopted %s", res.Environment, res.Provision.EnvironmentID, existing.ID)
	}
	if api.EnvironmentCount() != 1 {
		t.Errorf("EnvironmentCount = %d, want 1", api.EnvironmentCount())
	}
}

// A lost database, or a run that created the agent but failed to save, must
// not leave a second agent behind.
func TestApplyAdoptsAgentWithoutRecord(t *testing.T) {
	ctx := context.Background()
	api, _, cfg := newEnv(t)
	def := load(t, writeDefs(t, "test", agentMD, envYAML))
	first, err := provision.Apply(ctx, cfg, def)
	if err != nil {
		t.Fatal(err)
	}

	_, _, fresh := newEnv(t)
	fresh.API = api
	res, err := provision.Apply(ctx, fresh, def)
	if err != nil {
		t.Fatal(err)
	}
	if res.Environment != provision.Adopted || res.Agent != provision.Adopted {
		t.Errorf("actions = %s/%s, want adopted/adopted", res.Environment, res.Agent)
	}
	if res.Provision.Agent != first.Provision.Agent {
		t.Errorf("Agent = %+v, want the existing %+v (same definition, no new version)", res.Provision.Agent, first.Provision.Agent)
	}
	if api.AgentCount() != 1 || api.EnvironmentCount() != 1 {
		t.Errorf("AgentCount = %d, EnvironmentCount = %d, want 1 and 1", api.AgentCount(), api.EnvironmentCount())
	}
}

func TestApplyFailsOnAmbiguousAgentName(t *testing.T) {
	ctx := context.Background()
	api, s, cfg := newEnv(t)
	def := load(t, writeDefs(t, "test", agentMD, envYAML))
	for range 2 {
		if _, err := api.CreateAgent(ctx, def.Agent); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := provision.Apply(ctx, cfg, def); err == nil {
		t.Fatal("no error with two agents of the same name")
	}
	if api.AgentCount() != 2 {
		t.Errorf("AgentCount = %d, want 2", api.AgentCount())
	}
	if _, err := s.GetProvision(ctx, "test"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetProvision: err = %v, want ErrNotFound", err)
	}
}

type failingStore struct{ provision.Store }

func (failingStore) SaveProvision(context.Context, store.Provision) error {
	return errors.New("disk full")
}

func TestApplyRecoversFromFailedSave(t *testing.T) {
	ctx := context.Background()
	api, s, cfg := newEnv(t)
	def := load(t, writeDefs(t, "test", agentMD, envYAML))

	if _, err := provision.Apply(ctx, provision.Config{API: api, Store: failingStore{s}}, def); err == nil {
		t.Fatal("no error when saving fails")
	}
	res, err := provision.Apply(ctx, cfg, def)
	if err != nil {
		t.Fatal(err)
	}
	if res.Agent != provision.Adopted || api.AgentCount() != 1 || api.EnvironmentCount() != 1 {
		t.Errorf("Agent = %s, AgentCount = %d, EnvironmentCount = %d; want adopted, 1, 1",
			res.Agent, api.AgentCount(), api.EnvironmentCount())
	}
}
