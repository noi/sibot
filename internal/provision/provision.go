// Package provision creates or updates the agent and environment described
// by the definition files, and records what it made in the store so the bot
// can find them. It is what `sibot provision` runs.
package provision

import (
	"context"
	"errors"
	"fmt"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/store"
)

// Store is the part of *store.Store that provision uses.
type Store interface {
	GetProvision(ctx context.Context, name string) (store.Provision, error)
	SaveProvision(ctx context.Context, p store.Provision) error
}

type Config struct {
	API   agent.Provisioner
	Store Store
}

// Action says what Apply did to one resource.
type Action string

const (
	Unchanged Action = "unchanged"
	Created   Action = "created"
	Updated   Action = "updated"
	// Adopted means the store had no record, but a resource with the
	// definition's name already existed, so Apply updated it to match the
	// definition instead of creating a duplicate.
	Adopted Action = "adopted"
)

type Result struct {
	Provision   store.Provision
	Environment Action
	Agent       Action
}

// Apply makes the API match def. It calls the API only for the side whose
// hash differs from the stored record, and changes nothing when neither does.
//
// Without a record (first run, or the database was lost) it looks resources up
// by name before creating them. The environment must be looked up anyway,
// since a duplicate name fails with 409; doing the same for the agent keeps a
// lost database, or a run that failed between creating and saving, from
// leaving a second agent behind.
func Apply(ctx context.Context, cfg Config, def Definition) (Result, error) {
	prev, err := cfg.Store.GetProvision(ctx, def.Name)
	known := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return Result{}, fmt.Errorf("provision %s: %w", def.Name, err)
	}

	res := Result{Provision: store.Provision{
		Name:            def.Name,
		Agent:           prev.Agent,
		AgentHash:       def.AgentHash,
		EnvironmentID:   prev.EnvironmentID,
		EnvironmentHash: def.EnvironmentHash,
	}}

	res.Environment, res.Provision.EnvironmentID, err = applyEnvironment(ctx, cfg.API, def.Environment, known, prev, def.EnvironmentHash)
	if err != nil {
		return Result{}, fmt.Errorf("provision %s: %w", def.Name, err)
	}
	res.Agent, res.Provision.Agent, err = applyAgent(ctx, cfg.API, def.Agent, known, prev, def.AgentHash)
	if err != nil {
		return Result{}, fmt.Errorf("provision %s: %w", def.Name, err)
	}

	if res.Environment == Unchanged && res.Agent == Unchanged {
		res.Provision.UpdatedAt = prev.UpdatedAt
		return res, nil
	}
	if err := cfg.Store.SaveProvision(ctx, res.Provision); err != nil {
		return Result{}, fmt.Errorf("provision %s: %w", def.Name, err)
	}
	// Read it back for the UpdatedAt the store assigned.
	if res.Provision, err = cfg.Store.GetProvision(ctx, def.Name); err != nil {
		return Result{}, fmt.Errorf("provision %s: %w", def.Name, err)
	}
	return res, nil
}

// applyEnvironment updates a changed environment in place rather than
// creating a new one: environments aren't versioned, the ID the bot holds
// stays valid, and each session gets a fresh container, so new sessions pick
// up the change. Config keys deleted from the file keep their old values on
// the server, since an update preserves omitted fields.
func applyEnvironment(ctx context.Context, api agent.Provisioner, def agent.EnvironmentDef, known bool, prev store.Provision, hash string) (Action, string, error) {
	if known {
		if prev.EnvironmentHash == hash {
			return Unchanged, prev.EnvironmentID, nil
		}
		env, err := api.UpdateEnvironment(ctx, prev.EnvironmentID, def)
		if err != nil {
			return "", "", err
		}
		return Updated, env.ID, nil
	}
	env, found, err := api.FindEnvironmentByName(ctx, def.Name)
	if err != nil {
		return "", "", err
	}
	if !found {
		env, err = api.CreateEnvironment(ctx, def)
		if err != nil {
			return "", "", err
		}
		return Created, env.ID, nil
	}
	// Its config is unknown, so make it match the file.
	env, err = api.UpdateEnvironment(ctx, env.ID, def)
	if err != nil {
		return "", "", err
	}
	return Adopted, env.ID, nil
}

func applyAgent(ctx context.Context, api agent.Provisioner, def agent.AgentDef, known bool, prev store.Provision, hash string) (Action, agent.AgentRef, error) {
	if known {
		if prev.AgentHash == hash {
			return Unchanged, prev.Agent, nil
		}
		ref, err := api.UpdateAgent(ctx, prev.Agent.ID, def, 0)
		if err != nil {
			return "", agent.AgentRef{}, err
		}
		return Updated, ref, nil
	}
	found, ok, err := api.FindAgentByName(ctx, def.Name)
	if err != nil {
		return "", agent.AgentRef{}, err
	}
	if !ok {
		ref, err := api.CreateAgent(ctx, def)
		if err != nil {
			return "", agent.AgentRef{}, err
		}
		return Created, ref, nil
	}
	// An update identical to the current version makes no new version, so
	// this costs nothing when the agent already matches.
	ref, err := api.UpdateAgent(ctx, found.ID, def, 0)
	if err != nil {
		return "", agent.AgentRef{}, err
	}
	return Adopted, ref, nil
}
