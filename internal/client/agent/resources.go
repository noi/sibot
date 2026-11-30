package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Resources creates, reads, edits and retires the agent, environment and
// memory store that sibot makes for each bot. The API stays the source of
// truth for them; sibot keeps only their IDs.
type Resources interface {
	// FindEnvironmentByName ignores archived environments.
	FindEnvironmentByName(ctx context.Context, name string) (Environment, bool, error)
	CreateEnvironment(ctx context.Context, def EnvironmentDef) (Environment, error)
	// UpdateEnvironment edits the environment in place; its ID stays the same.
	// Config fields left out of def keep their current values.
	UpdateEnvironment(ctx context.Context, id string, def EnvironmentDef) (Environment, error)
	GetEnvironment(ctx context.Context, id string) (Environment, error)
	ArchiveEnvironment(ctx context.Context, id string) error
	// FindAgentByName ignores archived agents. More than one live agent with
	// the name is an error, since sibot couldn't tell which one is its own.
	FindAgentByName(ctx context.Context, name string) (AgentRef, bool, error)
	CreateAgent(ctx context.Context, def AgentDef) (AgentRef, error)
	// UpdateAgent creates a new version of the agent rather than editing it
	// in place. With base > 0 it fails with ErrConflict unless base is still
	// the agent's current version; 0 updates unconditionally.
	UpdateAgent(ctx context.Context, id string, def AgentDef, base int) (AgentRef, error)
	// ListAgentVersions returns every version of the agent, newest first.
	ListAgentVersions(ctx context.Context, id string) ([]AgentVersion, error)
	ArchiveAgent(ctx context.Context, id string) error
	// FindMemoryStoreByName ignores archived stores.
	FindMemoryStoreByName(ctx context.Context, name string) (MemoryStore, bool, error)
	CreateMemoryStore(ctx context.Context, def MemoryStoreDef) (MemoryStore, error)
	ArchiveMemoryStore(ctx context.Context, id string) error
	// DeleteMemoryStore removes the store and its memories for good.
	DeleteMemoryStore(ctx context.Context, id string) error
	// ListMemories returns the store's memories, without their content.
	ListMemories(ctx context.Context, storeID string) ([]Memory, error)
}

// AgentVersion is one version of an agent as the API keeps it.
type AgentVersion struct {
	Version   int
	CreatedAt time.Time
	Model     string
	System    string
	// Tools are the names of the enabled built-in tools.
	Tools []string
}

type MemoryStoreDef struct {
	Name        string
	Description string
	Metadata    map[string]string
}

type MemoryStore struct {
	ID   string
	Name string
}

type Memory struct {
	Path      string
	Size      int64
	UpdatedAt time.Time
}

type MemoryAccess string

const (
	ReadWrite MemoryAccess = "read_write"
	ReadOnly  MemoryAccess = "read_only"
)

type NetworkingType string

const (
	// Limited allows only AllowedHosts (plus the package registries when
	// AllowPackageManagers is set).
	Limited      NetworkingType = "limited"
	Unrestricted NetworkingType = "unrestricted"
)

// Networking is the part of a cloud environment's config that sibot edits.
type Networking struct {
	Type NetworkingType
	// AllowedHosts are bare hostnames, optionally with a leading "*.". They
	// also bound web_fetch and web_search.
	AllowedHosts         []string
	AllowPackageManagers bool
	AllowMCPServers      bool
}

type networkingJSON struct {
	Type NetworkingType `json:"type"`
	// A pointer so that a limited network sends an empty list (on an update
	// the API keeps fields left out) and an unrestricted one sends none.
	AllowedHosts         *[]string `json:"allowed_hosts,omitempty"`
	AllowPackageManagers bool      `json:"allow_package_managers"`
	AllowMCPServers      bool      `json:"allow_mcp_servers"`
}

type cloudConfigJSON struct {
	Type       string         `json:"type"`
	Networking networkingJSON `json:"networking"`
}

// CloudConfig is the environment config for a cloud sandbox with n.
func CloudConfig(n Networking) json.RawMessage {
	nj := networkingJSON{Type: n.Type, AllowPackageManagers: n.AllowPackageManagers, AllowMCPServers: n.AllowMCPServers}
	if n.Type == Limited {
		hosts := append([]string{}, n.AllowedHosts...)
		nj.AllowedHosts = &hosts
	}
	raw, _ := json.Marshal(cloudConfigJSON{Type: "cloud", Networking: nj})
	return raw
}

// ParseNetworking reads the networking part of an environment config.
func ParseNetworking(config json.RawMessage) (Networking, error) {
	var c cloudConfigJSON
	if err := json.Unmarshal(config, &c); err != nil {
		return Networking{}, fmt.Errorf("environment config: %w", err)
	}
	if c.Type != "cloud" {
		return Networking{}, fmt.Errorf("environment config: type %q, want cloud", c.Type)
	}
	n := c.Networking
	switch n.Type {
	case Limited, Unrestricted:
	default:
		return Networking{}, fmt.Errorf("environment config: networking type %q", n.Type)
	}
	out := Networking{Type: n.Type, AllowPackageManagers: n.AllowPackageManagers, AllowMCPServers: n.AllowMCPServers}
	if n.AllowedHosts != nil {
		out.AllowedHosts = *n.AllowedHosts
	}
	return out, nil
}
