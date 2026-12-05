package fake

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/noi/sibot/internal/client/agent"
)

// Vault is a vault as the fake holds it, secrets included.
type Vault struct {
	agent.VaultDef
	Credentials map[string]EnvCredential
}

// EnvCredential is a credential as the fake holds it.
type EnvCredential struct {
	agent.EnvCredentialDef
	ID string
}

func (c *Client) CreateVault(_ context.Context, def agent.VaultDef) (agent.Vault, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.takeFailure("vault"); err != nil {
		return agent.Vault{}, err
	}
	id := c.nextID("vlt")
	c.vaults[id] = &Vault{VaultDef: def, Credentials: map[string]EnvCredential{}}
	return agent.Vault{ID: id, Name: def.Name}, nil
}

func (c *Client) DeleteVault(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.vaults[id]; !ok {
		return fmt.Errorf("vault %s: %w", id, agent.ErrNotFound)
	}
	delete(c.vaults, id)
	return nil
}

func (c *Client) CreateEnvCredential(_ context.Context, vaultID string, def agent.EnvCredentialDef) (agent.Credential, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.vaults[vaultID]
	if !ok {
		return agent.Credential{}, fmt.Errorf("vault %s: %w", vaultID, agent.ErrNotFound)
	}
	if err := c.takeFailure("credential"); err != nil {
		return agent.Credential{}, err
	}
	def.AllowedHosts = slices.Clone(def.AllowedHosts)
	def.Metadata = cloneMap(def.Metadata)
	cr := EnvCredential{EnvCredentialDef: def, ID: c.nextID("vcrd")}
	v.Credentials[cr.ID] = cr
	return toCredential(vaultID, cr), nil
}

func (c *Client) UpdateEnvCredential(_ context.Context, vaultID, id string, upd agent.EnvCredentialUpdate) (agent.Credential, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cr, err := c.credentialLocked(vaultID, id)
	if err != nil {
		return agent.Credential{}, err
	}
	if upd.Secret != "" {
		cr.Secret = upd.Secret
	}
	if upd.AllowedHosts != nil {
		cr.AllowedHosts = slices.Clone(upd.AllowedHosts)
	}
	c.vaults[vaultID].Credentials[id] = cr
	return toCredential(vaultID, cr), nil
}

func (c *Client) DeleteCredential(_ context.Context, vaultID, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.credentialLocked(vaultID, id); err != nil {
		return err
	}
	delete(c.vaults[vaultID].Credentials, id)
	return nil
}

func (c *Client) credentialLocked(vaultID, id string) (EnvCredential, error) {
	v, ok := c.vaults[vaultID]
	if !ok {
		return EnvCredential{}, fmt.Errorf("vault %s: %w", vaultID, agent.ErrNotFound)
	}
	cr, ok := v.Credentials[id]
	if !ok {
		return EnvCredential{}, fmt.Errorf("credential %s in vault %s: %w", id, vaultID, agent.ErrNotFound)
	}
	return cr, nil
}

// Vaults are the live vaults by ID.
func (c *Client) Vaults() map[string]Vault {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]Vault, len(c.vaults))
	for id, v := range c.vaults {
		out[id] = Vault{VaultDef: v.VaultDef, Credentials: maps.Clone(v.Credentials)}
	}
	return out
}

func toCredential(vaultID string, cr EnvCredential) agent.Credential {
	return agent.Credential{ID: cr.ID, VaultID: vaultID, Name: cr.Name, AllowedHosts: slices.Clone(cr.AllowedHosts)}
}
