package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/noi/sibot/internal/client/agent"
)

// Provision is what `sibot provision` created from one pair of definition
// files (agents/<name>.md and environments/<name>.yaml). The bot only reads it.
type Provision struct {
	Name  string
	Agent agent.AgentRef
	// AgentHash is the hash of the agent definition the version was made
	// from; provision makes a new version only when it changes.
	AgentHash       string
	EnvironmentID   string
	EnvironmentHash string
	// UpdatedAt is set by SaveProvision.
	UpdatedAt time.Time
}

// GetProvision returns ErrNotFound when `sibot provision` hasn't run yet.
func (s *Store) GetProvision(ctx context.Context, name string) (Provision, error) {
	var (
		p       = Provision{Name: name}
		updated int64
	)
	err := s.db.QueryRowContext(ctx, `
SELECT agent_id, agent_version, agent_hash, environment_id, environment_hash, updated_at
FROM provisions WHERE name = ?`, name).
		Scan(&p.Agent.ID, &p.Agent.Version, &p.AgentHash, &p.EnvironmentID, &p.EnvironmentHash, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Provision{}, fmt.Errorf("store: get provision %q: %w", name, ErrNotFound)
	}
	if err != nil {
		return Provision{}, fmt.Errorf("store: get provision %q: %w", name, err)
	}
	p.UpdatedAt = fromMillis(updated)
	return p, nil
}

// SaveProvision replaces the record for p.Name.
func (s *Store) SaveProvision(ctx context.Context, p Provision) error {
	if p.Name == "" || p.Agent.ID == "" || p.EnvironmentID == "" {
		return fmt.Errorf("store: save provision %q: name, agent ID and environment ID are required", p.Name)
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO provisions (name, agent_id, agent_version, agent_hash, environment_id, environment_hash, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (name) DO UPDATE SET
	agent_id = excluded.agent_id,
	agent_version = excluded.agent_version,
	agent_hash = excluded.agent_hash,
	environment_id = excluded.environment_id,
	environment_hash = excluded.environment_hash,
	updated_at = excluded.updated_at`,
		p.Name, p.Agent.ID, p.Agent.Version, p.AgentHash, p.EnvironmentID, p.EnvironmentHash, s.nowMillis())
	if err != nil {
		return fmt.Errorf("store: save provision %q: %w", p.Name, err)
	}
	return nil
}
