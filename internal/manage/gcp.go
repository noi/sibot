package manage

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/gcpaccess"
	"github.com/noi/sibot/internal/store"
)

func vaultName(id string) string      { return "sibot-vault-" + id }
func credentialName(id string) string { return "sibot-gcp-" + id }

// GCPState is a bot's Google Cloud access as the admin UI shows it.
type GCPState struct {
	store.GCPSettings
	Check store.GCPCheck
	// CheckPending is true while the bot service hasn't answered the last
	// check request.
	CheckPending bool
	// SharedWith are the other bots that act as the same service account,
	// and so see the same data.
	SharedWith []store.Bot
}

func (s *Service) GCP(ctx context.Context, id string) (GCPState, error) {
	g, err := s.store.GetGCP(ctx, id)
	if err != nil {
		return GCPState{}, err
	}
	chk, err := s.store.GetGCPCheck(ctx, id)
	if err != nil {
		return GCPState{}, err
	}
	st := GCPState{GCPSettings: g.GCPSettings, Check: chk, CheckPending: g.ServiceAccount != "" && g.CheckPending(chk)}
	if g.ServiceAccount == "" {
		return st, nil
	}
	all, err := s.store.ListGCP(ctx)
	if err != nil {
		return GCPState{}, err
	}
	for other, og := range all {
		if other == id || og.ServiceAccount != g.ServiceAccount {
			continue
		}
		b, err := s.store.GetBot(ctx, other)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return GCPState{}, err
		}
		st.SharedWith = append(st.SharedWith, b)
	}
	slices.SortFunc(st.SharedWith, func(a, b store.Bot) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return st, nil
}

// SetGCP replaces the bot's service account and services, and brings what
// they control in line, in this order: the vault and its credential (whose
// substitution hosts are the enabled services' hosts; with every service
// off it is deleted), the environment's allowed hosts, and a new agent
// version with the enabled services' prompt sections. Then the settings
// are saved, which asks the bot service for a permission check.
//
// The credential reaches running sessions from their next turn; the
// environment and agent version only new sessions, so turning a service on
// applies to new threads. Turning one off (or replacing the service account)
// also stops the bot's running turns, which would otherwise keep the old
// access until they end. It returns how many it stopped.
//
// A failure partway leaves the settings unsaved; saving again finishes the
// job, since each step brings its part in line with the new settings
// whatever state it finds.
func (s *Service) SetGCP(ctx context.Context, id string, set store.GCPSettings) (int, error) {
	set = gcpaccess.Normalize(set)
	if err := gcpaccess.Validate(set); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	b, err := s.store.GetBot(ctx, id)
	if err != nil {
		return 0, err
	}
	if !complete(b) {
		return 0, ErrIncomplete
	}
	old, err := s.store.GetGCP(ctx, id)
	if err != nil {
		return 0, err
	}
	on := gcpaccess.Enabled(set)
	if err := s.syncCredential(ctx, b, old, on); err != nil {
		return 0, err
	}
	if err := s.syncEnvironmentHosts(ctx, b, on); err != nil {
		return 0, err
	}
	if err := s.refreshAgent(ctx, b, set); err != nil {
		return 0, err
	}
	revoke := gcpaccess.Narrowed(old.GCPSettings, set)
	if err := s.store.SaveGCPSettings(ctx, id, set, revoke); err != nil {
		return 0, err
	}
	if !revoke {
		return 0, nil
	}
	return s.interruptRunning(ctx, id), nil
}

// RecheckGCP asks the bot service to check the bot's service account again.
func (s *Service) RecheckGCP(ctx context.Context, id string) error {
	g, err := s.store.GetGCP(ctx, id)
	if err != nil {
		return err
	}
	if g.ServiceAccount == "" {
		return fmt.Errorf("%w: no service account to check", ErrInvalid)
	}
	return s.store.RequestGCPCheck(ctx, id)
}

func (s *Service) syncCredential(ctx context.Context, b store.Bot, g store.GCP, on []gcpaccess.Service) error {
	if len(on) == 0 {
		if g.CredentialID == "" {
			return nil
		}
		if err := s.api.DeleteCredential(ctx, g.VaultID, g.CredentialID); err != nil && !gone(err) {
			return fmt.Errorf("delete GCP credential of bot %s: %w", b.ID, err)
		}
		return s.store.SaveGCPResources(ctx, b.ID, g.VaultID, "")
	}
	hosts := gcpaccess.Hosts(on)
	if g.VaultID == "" {
		v, err := s.api.CreateVault(ctx, agent.VaultDef{Name: vaultName(b.ID), Metadata: metadata(b.ID)})
		if err != nil {
			return fmt.Errorf("make vault of bot %s: %w", b.ID, err)
		}
		g.VaultID = v.ID
		if err := s.store.SaveGCPResources(ctx, b.ID, g.VaultID, ""); err != nil {
			return err
		}
	}
	if g.CredentialID != "" {
		// Always sent, not only when the settings' hosts changed: an
		// earlier save may have failed after updating it.
		_, err := s.api.UpdateEnvCredential(ctx, g.VaultID, g.CredentialID, agent.EnvCredentialUpdate{AllowedHosts: hosts})
		if err == nil || !gone(err) {
			if err != nil {
				return fmt.Errorf("update GCP credential of bot %s: %w", b.ID, err)
			}
			return nil
		}
		// Deleted outside sibot: make it again.
	}
	cr, err := s.api.CreateEnvCredential(ctx, g.VaultID, agent.EnvCredentialDef{
		Name: credentialName(b.ID), EnvVar: gcpaccess.EnvVar, Secret: gcpaccess.UnsetToken,
		AllowedHosts: hosts, Metadata: metadata(b.ID),
	})
	if err != nil {
		return fmt.Errorf("make GCP credential of bot %s: %w", b.ID, err)
	}
	return s.store.SaveGCPResources(ctx, b.ID, g.VaultID, cr.ID)
}

func (s *Service) syncEnvironmentHosts(ctx context.Context, b store.Bot, on []gcpaccess.Service) error {
	e, err := s.api.GetEnvironment(ctx, b.EnvironmentID)
	if err != nil {
		return err
	}
	n, err := agent.ParseNetworking(e.Config)
	if err != nil {
		return err
	}
	hosts := gcpaccess.WithHosts(n.AllowedHosts, on)
	if slices.Equal(hosts, n.AllowedHosts) {
		return nil
	}
	n.AllowedHosts = hosts
	if err := validateNetworking(n); err != nil {
		return err
	}
	_, err = s.api.UpdateEnvironment(ctx, b.EnvironmentID, agent.EnvironmentDef{
		Name: envName(b.ID), Description: "sibot bot " + b.Name, Metadata: metadata(b.ID), Config: agent.CloudConfig(n),
	})
	return err
}

// refreshAgent makes a new version of the bot's agent from its newest one,
// with the fixed part for set. Nothing changes when the prompt would be the
// same.
func (s *Service) refreshAgent(ctx context.Context, b store.Bot, set store.GCPSettings) error {
	versions, err := s.api.ListAgentVersions(ctx, b.AgentID)
	if err != nil {
		return err
	}
	if len(versions) == 0 {
		return ErrIncomplete
	}
	latest := versions[0]
	botPart, _, _, _ := splitPrompt(latest.System)
	ref, err := s.api.UpdateAgent(ctx, b.AgentID, agentDef(b, latest.Model, latest.Tools, botPart, set), latest.Version)
	if err != nil {
		return err
	}
	if ref.Version == latest.Version {
		return nil
	}
	return s.store.RecordAgentVersion(ctx, b.ID, store.AgentVersion{
		Version: ref.Version, Summary: "Google Cloud access changed", FixedVersion: FixedVersion, FixedLanguage: b.PromptLanguage,
	})
}

// interruptRunning stops the turns the bot's sessions are running, and
// returns how many. Failures are logged: the settings are saved by then.
func (s *Service) interruptRunning(ctx context.Context, id string) int {
	threads, err := s.store.Bot(id).ListActiveThreads(ctx)
	if err != nil {
		s.log.ErrorContext(ctx, "manage: list threads to interrupt", "bot", id, "err", err)
		return 0
	}
	n := 0
	for _, t := range threads {
		sess, err := s.agent.GetSession(ctx, t.SessionID)
		if err != nil {
			if !gone(err) {
				s.log.WarnContext(ctx, "manage: get session to interrupt", "bot", id, "session", t.SessionID, "err", err)
			}
			continue
		}
		if sess.Status != agent.StatusRunning && sess.Status != agent.StatusRescheduling {
			continue
		}
		if err := s.agent.Interrupt(ctx, t.SessionID); err != nil {
			s.log.WarnContext(ctx, "manage: interrupt session", "bot", id, "session", t.SessionID, "err", err)
			continue
		}
		n++
	}
	return n
}
