package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/noi/sibot/internal/client/agent"
)

var _ agent.Resources = (*Client)(nil)

// memoryBetaHeader is the beta memory stores are written against. They don't
// take betaHeader, and a request carrying both is rejected; since the
// client-level header overrides the one the SDK sets per service, every
// memory store call sets this one itself.
const memoryBetaHeader = "agent-memory-2026-07-22"

func memoryBeta() option.RequestOption {
	return option.WithHeader("anthropic-beta", memoryBetaHeader)
}

func (c *Client) GetEnvironment(ctx context.Context, id string) (agent.Environment, error) {
	e, err := c.sdk.Beta.Environments.Get(ctx, id, anthropic.BetaEnvironmentGetParams{})
	if err != nil {
		return agent.Environment{}, wrapErr("get environment "+id, err)
	}
	var raw struct {
		Config json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal([]byte(e.RawJSON()), &raw); err != nil {
		return agent.Environment{}, fmt.Errorf("get environment %s: %w", id, err)
	}
	return agent.Environment{ID: e.ID, Name: e.Name, Config: raw.Config}, nil
}

func (c *Client) ArchiveEnvironment(ctx context.Context, id string) error {
	_, err := c.sdk.Beta.Environments.Archive(ctx, id, anthropic.BetaEnvironmentArchiveParams{})
	return wrapErr("archive environment "+id, err)
}

func (c *Client) ListAgentVersions(ctx context.Context, id string) ([]agent.AgentVersion, error) {
	var out []agent.AgentVersion
	it := c.sdk.Beta.Agents.Versions.ListAutoPaging(ctx, id, anthropic.BetaAgentVersionListParams{})
	for it.Next() {
		v, err := toAgentVersion(it.Current())
		if err != nil {
			return nil, fmt.Errorf("list versions of agent %s: %w", id, err)
		}
		out = append(out, v)
	}
	if err := it.Err(); err != nil {
		return nil, wrapErr("list versions of agent "+id, err)
	}
	// The API's order isn't documented; callers rely on newest first.
	slices.SortFunc(out, func(a, b agent.AgentVersion) int { return b.Version - a.Version })
	return out, nil
}

// toAgentVersion reads the tools from the raw JSON, for the same reason
// toolset writes them by hand: the SDK has a Go type per tool name.
func toAgentVersion(a anthropic.BetaManagedAgentsAgent) (agent.AgentVersion, error) {
	var raw struct {
		Tools []struct {
			Type          string `json:"type"`
			DefaultConfig struct {
				Enabled *bool `json:"enabled"`
			} `json:"default_config"`
			Configs []struct {
				Name    string `json:"name"`
				Enabled *bool  `json:"enabled"`
			} `json:"configs"`
		} `json:"tools"`
	}
	if err := json.Unmarshal([]byte(a.RawJSON()), &raw); err != nil {
		return agent.AgentVersion{}, err
	}
	// A version is never edited, so its updated_at is when it was made;
	// created_at is the agent's.
	v := agent.AgentVersion{Version: int(a.Version), CreatedAt: a.UpdatedAt, Model: a.Model.ID, System: a.System}
	for _, ts := range raw.Tools {
		if ts.Type != toolsetType {
			continue
		}
		// A toolset enabled by default (as the Console makes them) lists
		// only the exceptions; sibot can't name the rest, so it reports
		// what it can see.
		for _, cfg := range ts.Configs {
			if cfg.Enabled == nil || *cfg.Enabled {
				v.Tools = append(v.Tools, cfg.Name)
			}
		}
	}
	return v, nil
}

func (c *Client) ArchiveAgent(ctx context.Context, id string) error {
	_, err := c.sdk.Beta.Agents.Archive(ctx, id, anthropic.BetaAgentArchiveParams{})
	return wrapErr("archive agent "+id, err)
}

// FindMemoryStoreByName pages through every live store, since the API has
// no name filter.
func (c *Client) FindMemoryStoreByName(ctx context.Context, name string) (agent.MemoryStore, bool, error) {
	it := c.sdk.Beta.MemoryStores.ListAutoPaging(ctx, anthropic.BetaMemoryStoreListParams{}, memoryBeta())
	for it.Next() {
		s := it.Current()
		if s.Name == name && s.ArchivedAt.IsZero() {
			return agent.MemoryStore{ID: s.ID, Name: s.Name}, true, nil
		}
	}
	if err := it.Err(); err != nil {
		return agent.MemoryStore{}, false, wrapErr("list memory stores", err)
	}
	return agent.MemoryStore{}, false, nil
}

func (c *Client) CreateMemoryStore(ctx context.Context, def agent.MemoryStoreDef) (agent.MemoryStore, error) {
	p := anthropic.BetaMemoryStoreNewParams{Name: def.Name, Metadata: def.Metadata}
	if def.Description != "" {
		p.Description = anthropic.String(def.Description)
	}
	s, err := c.sdk.Beta.MemoryStores.New(ctx, p, memoryBeta())
	if err != nil {
		return agent.MemoryStore{}, wrapErr("create memory store "+def.Name, err)
	}
	return agent.MemoryStore{ID: s.ID, Name: s.Name}, nil
}

func (c *Client) ArchiveMemoryStore(ctx context.Context, id string) error {
	_, err := c.sdk.Beta.MemoryStores.Archive(ctx, id, anthropic.BetaMemoryStoreArchiveParams{}, memoryBeta())
	return wrapErr("archive memory store "+id, err)
}

func (c *Client) DeleteMemoryStore(ctx context.Context, id string) error {
	_, err := c.sdk.Beta.MemoryStores.Delete(ctx, id, anthropic.BetaMemoryStoreDeleteParams{}, memoryBeta())
	return wrapErr("delete memory store "+id, err)
}

func (c *Client) ListMemories(ctx context.Context, storeID string) ([]agent.Memory, error) {
	var out []agent.Memory
	it := c.sdk.Beta.MemoryStores.Memories.ListAutoPaging(ctx, storeID, anthropic.BetaMemoryStoreMemoryListParams{}, memoryBeta())
	for it.Next() {
		var m struct {
			Type             string    `json:"type"`
			Path             string    `json:"path"`
			ContentSizeBytes int64     `json:"content_size_bytes"`
			UpdatedAt        time.Time `json:"updated_at"`
		}
		if err := json.Unmarshal([]byte(it.Current().RawJSON()), &m); err != nil {
			return nil, fmt.Errorf("list memories of %s: %w", storeID, err)
		}
		// Directory entries ("memory_prefix") aren't memories.
		if m.Type != "memory" {
			continue
		}
		out = append(out, agent.Memory{Path: m.Path, Size: m.ContentSizeBytes, UpdatedAt: m.UpdatedAt})
	}
	if err := it.Err(); err != nil {
		return nil, wrapErr("list memories of "+storeID, err)
	}
	return out, nil
}
