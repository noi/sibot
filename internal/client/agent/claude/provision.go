package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"

	"github.com/noi/sibot/internal/client/agent"
)

// FindEnvironmentByName pages through every environment, since the API has
// no name filter.
func (c *Client) FindEnvironmentByName(ctx context.Context, name string) (agent.Environment, bool, error) {
	it := c.sdk.Beta.Environments.ListAutoPaging(ctx, anthropic.BetaEnvironmentListParams{})
	for it.Next() {
		e := it.Current()
		if e.Name == name {
			return agent.Environment{ID: e.ID, Name: e.Name}, true, nil
		}
	}
	if err := it.Err(); err != nil {
		return agent.Environment{}, false, wrapErr("list environments", err)
	}
	return agent.Environment{}, false, nil
}

func (c *Client) CreateEnvironment(ctx context.Context, def agent.EnvironmentDef) (agent.Environment, error) {
	p := anthropic.BetaEnvironmentNewParams{Name: def.Name, Metadata: def.Metadata}
	if def.Description != "" {
		p.Description = param.NewOpt(def.Description)
	}
	if len(def.Config) > 0 {
		p.Config = param.Override[anthropic.BetaEnvironmentNewParamsConfigUnion](def.Config)
	}
	e, err := c.sdk.Beta.Environments.New(ctx, p)
	if err != nil {
		return agent.Environment{}, wrapErr("create environment "+def.Name, err)
	}
	return agent.Environment{ID: e.ID, Name: e.Name}, nil
}

func (c *Client) UpdateEnvironment(ctx context.Context, id string, def agent.EnvironmentDef) (agent.Environment, error) {
	p := anthropic.BetaEnvironmentUpdateParams{Name: param.NewOpt(def.Name), Metadata: def.Metadata}
	if def.Description != "" {
		p.Description = param.NewOpt(def.Description)
	}
	if len(def.Config) > 0 {
		p.Config = param.Override[anthropic.BetaEnvironmentUpdateParamsConfigUnion](def.Config)
	}
	e, err := c.sdk.Beta.Environments.Update(ctx, id, p)
	if err != nil {
		return agent.Environment{}, wrapErr("update environment "+id, err)
	}
	return agent.Environment{ID: e.ID, Name: e.Name}, nil
}

// FindAgentByName pages through every live agent, since the API has no name
// filter.
func (c *Client) FindAgentByName(ctx context.Context, name string) (agent.AgentRef, bool, error) {
	var found []agent.AgentRef
	it := c.sdk.Beta.Agents.ListAutoPaging(ctx, anthropic.BetaAgentListParams{})
	for it.Next() {
		a := it.Current()
		if a.Name == name {
			found = append(found, agent.AgentRef{ID: a.ID, Version: int(a.Version)})
		}
	}
	if err := it.Err(); err != nil {
		return agent.AgentRef{}, false, wrapErr("list agents", err)
	}
	switch len(found) {
	case 0:
		return agent.AgentRef{}, false, nil
	case 1:
		return found[0], true, nil
	default:
		ids := make([]string, len(found))
		for i, a := range found {
			ids[i] = a.ID
		}
		return agent.AgentRef{}, false, fmt.Errorf("find agent %q: %d agents have this name (%s); archive the extra ones", name, len(found), strings.Join(ids, ", "))
	}
}

func (c *Client) CreateAgent(ctx context.Context, def agent.AgentDef) (agent.AgentRef, error) {
	tools, err := toolset(def.Tools)
	if err != nil {
		return agent.AgentRef{}, err
	}
	p := anthropic.BetaAgentNewParams{
		Name:     def.Name,
		Metadata: def.Metadata,
		Model:    anthropic.BetaManagedAgentsModelConfigParams{ID: def.Model},
		Tools:    []anthropic.BetaAgentNewParamsToolUnion{param.Override[anthropic.BetaAgentNewParamsToolUnion](tools)},
	}
	if def.Description != "" {
		p.Description = param.NewOpt(def.Description)
	}
	if def.System != "" {
		p.System = param.NewOpt(def.System)
	}
	a, err := c.sdk.Beta.Agents.New(ctx, p)
	if err != nil {
		return agent.AgentRef{}, wrapErr("create agent "+def.Name, err)
	}
	return agent.AgentRef{ID: a.ID, Version: int(a.Version)}, nil
}

// UpdateAgent replaces the whole definition.
func (c *Client) UpdateAgent(ctx context.Context, id string, def agent.AgentDef, base int) (agent.AgentRef, error) {
	tools, err := toolset(def.Tools)
	if err != nil {
		return agent.AgentRef{}, err
	}
	p := anthropic.BetaAgentUpdateParams{
		Name:     param.NewOpt(def.Name),
		Metadata: def.Metadata,
		Model:    anthropic.BetaManagedAgentsModelConfigParams{ID: def.Model},
		// An empty string clears the prompt; omitting it would keep the old one.
		System: param.NewOpt(def.System),
		Tools:  []anthropic.BetaAgentUpdateParamsToolUnion{param.Override[anthropic.BetaAgentUpdateParamsToolUnion](tools)},
	}
	if def.Description != "" {
		p.Description = param.NewOpt(def.Description)
	}
	if base > 0 {
		p.Version = param.NewOpt(int64(base))
	}
	a, err := c.sdk.Beta.Agents.Update(ctx, id, p)
	if err != nil {
		return agent.AgentRef{}, wrapErr("update agent "+id, err)
	}
	return agent.AgentRef{ID: a.ID, Version: int(a.Version)}, nil
}

const toolsetType = "agent_toolset_20260401"

// toolset enables exactly the listed built-in tools. The JSON is built by hand
// because the SDK has one Go type per tool name, which would leave no way to
// pass a tool name added during the beta.
func toolset(tools []agent.Tool) (json.RawMessage, error) {
	type policy struct {
		Type agent.ToolPermission `json:"type"`
	}
	type toolConfig struct {
		Name             string `json:"name"`
		Enabled          bool   `json:"enabled"`
		PermissionPolicy policy `json:"permission_policy"`
	}
	configs := make([]toolConfig, 0, len(tools))
	for _, t := range tools {
		perm := t.Permission
		if perm == "" {
			perm = agent.AlwaysAllow
		}
		configs = append(configs, toolConfig{Name: t.Name, Enabled: true, PermissionPolicy: policy{perm}})
	}
	raw, err := json.Marshal(map[string]any{
		"type":           toolsetType,
		"default_config": map[string]bool{"enabled": false},
		"configs":        configs,
	})
	if err != nil {
		return nil, fmt.Errorf("encode tools: %w", err)
	}
	return raw, nil
}
