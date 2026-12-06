package firestore

import (
	"context"
	"fmt"
	"time"

	fs "cloud.google.com/go/firestore"

	"github.com/noi/sibot/internal/store"
)

// gcpDoc is the gcp field of a bot's document.
type gcpDoc struct {
	ServiceAccount   string                   `firestore:"serviceAccount"`
	Services         map[string]gcpServiceDoc `firestore:"services"`
	VaultID          string                   `firestore:"vaultId"`
	CredentialID     string                   `firestore:"credentialId"`
	CheckRequestedAt *time.Time               `firestore:"checkRequestedAt"`
	RevokedAt        *time.Time               `firestore:"revokedAt"`
	UpdatedAt        time.Time                `firestore:"updatedAt"`
}

type gcpServiceDoc struct {
	Enabled  bool                `firestore:"enabled"`
	Settings map[string][]string `firestore:"settings"`
}

func (d *gcpDoc) gcp() store.GCP {
	if d == nil {
		return store.GCP{}
	}
	g := store.GCP{
		GCPSettings: store.GCPSettings{ServiceAccount: d.ServiceAccount},
		VaultID:     d.VaultID, CredentialID: d.CredentialID,
		CheckRequestedAt: deref(d.CheckRequestedAt), RevokedAt: deref(d.RevokedAt), UpdatedAt: d.UpdatedAt,
	}
	if len(d.Services) > 0 {
		g.Services = map[string]store.GCPService{}
		for k, v := range d.Services {
			g.Services[k] = store.GCPService{Enabled: v.Enabled, Settings: v.Settings}
		}
	}
	return g
}

func deref(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func (s *Store) GetGCP(ctx context.Context, botID string) (store.GCP, error) {
	if botID == "" {
		return store.GCP{}, fmt.Errorf("store: get GCP: %w", store.ErrNotFound)
	}
	snap, err := s.botRef(botID).Get(ctx)
	if err != nil {
		return store.GCP{}, wrap("get GCP of bot "+botID, err)
	}
	var d botDoc
	if err := snap.DataTo(&d); err != nil {
		return store.GCP{}, wrap("get GCP of bot "+botID, err)
	}
	if d.Deleted {
		return store.GCP{}, fmt.Errorf("store: get GCP of bot %s: %w", botID, store.ErrNotFound)
	}
	return d.GCP.gcp(), nil
}

func (s *Store) ListGCP(ctx context.Context) (map[string]store.GCP, error) {
	snaps, err := s.c.Collection(colBots).Where("deleted", "==", false).Documents(ctx).GetAll()
	if err != nil {
		return nil, wrap("list GCP", err)
	}
	out := map[string]store.GCP{}
	for _, snap := range snaps {
		var d botDoc
		if err := snap.DataTo(&d); err != nil {
			return nil, wrap("list GCP", err)
		}
		if d.GCP != nil {
			out[snap.Ref.ID] = d.GCP.gcp()
		}
	}
	return out, nil
}

// updateGCP sets fields of the bot's gcp map, which Firestore makes if
// missing.
func (s *Store) updateGCP(ctx context.Context, op, botID string, fields map[string]any) error {
	now := s.nowMs()
	ups := []fs.Update{{Path: "gcp.updatedAt", Value: now}}
	for k, v := range fields {
		ups = append(ups, fs.Update{Path: "gcp." + k, Value: v})
	}
	return s.updateLive(ctx, op, botID, ups...)
}

func (s *Store) SaveGCPSettings(ctx context.Context, botID string, set store.GCPSettings, revoke bool) error {
	services := map[string]gcpServiceDoc{}
	for k, v := range set.Services {
		settings := v.Settings
		if settings == nil {
			settings = map[string][]string{}
		}
		services[k] = gcpServiceDoc{Enabled: v.Enabled, Settings: settings}
	}
	now := s.nowMs()
	fields := map[string]any{"serviceAccount": set.ServiceAccount, "services": services, "checkRequestedAt": now}
	if revoke {
		fields["revokedAt"] = now
	}
	return s.updateGCP(ctx, "save GCP settings of bot "+botID, botID, fields)
}

func (s *Store) SaveGCPResources(ctx context.Context, botID, vaultID, credentialID string) error {
	return s.updateGCP(ctx, "save GCP resources of bot "+botID, botID, map[string]any{"vaultId": vaultID, "credentialId": credentialID})
}

func (s *Store) RequestGCPCheck(ctx context.Context, botID string) error {
	return s.updateGCP(ctx, "request GCP check of bot "+botID, botID, map[string]any{"checkRequestedAt": s.nowMs()})
}

type gcpCheckDoc struct {
	RequestedAt *time.Time      `firestore:"requestedAt"`
	CheckedAt   *time.Time      `firestore:"checkedAt"`
	Error       string          `firestore:"error"`
	Findings    []gcpFindingDoc `firestore:"findings"`
	TurnError   string          `firestore:"turnError"`
	TurnErrorAt *time.Time      `firestore:"turnErrorAt"`
}

type gcpFindingDoc struct {
	Service  string   `firestore:"service"`
	Field    string   `firestore:"field"`
	Resource string   `firestore:"resource"`
	Missing  []string `firestore:"missing"`
	Unneeded []string `firestore:"unneeded"`
	Error    string   `firestore:"error"`
}

// setCheck merges fields into the bot's check document, in a transaction
// that first makes sure the bot is live.
func (s *Store) setCheck(ctx context.Context, op, botID string, fields map[string]any) error {
	if botID == "" {
		return fmt.Errorf("store: %s: %w", op, store.ErrNotFound)
	}
	return s.tx(ctx, op, func(_ context.Context, tx *fs.Transaction) error {
		if _, err := liveBot(tx, s.botRef(botID)); err != nil {
			return err
		}
		return tx.Set(s.c.Collection(colGCPChecks).Doc(botID), fields, fs.MergeAll)
	})
}

func timeOrNil(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return time.UnixMilli(t.UnixMilli())
}

func (s *Store) SaveGCPCheck(ctx context.Context, botID string, c store.GCPCheck) error {
	findings := []map[string]any{}
	for _, f := range c.Findings {
		findings = append(findings, map[string]any{
			"service": f.Service, "field": f.Field, "resource": f.Resource,
			"missing": f.Missing, "unneeded": f.Unneeded, "error": f.Error,
		})
	}
	return s.setCheck(ctx, "save GCP check of bot "+botID, botID, map[string]any{
		"requestedAt": timeOrNil(c.RequestedAt), "checkedAt": s.nowMs(), "error": c.Error, "findings": findings,
	})
}

func (s *Store) SaveGCPTurnError(ctx context.Context, botID, msg string) error {
	var at any
	if msg != "" {
		at = s.nowMs()
	}
	return s.setCheck(ctx, "save GCP turn error of bot "+botID, botID, map[string]any{"turnError": msg, "turnErrorAt": at})
}

func (s *Store) GetGCPCheck(ctx context.Context, botID string) (store.GCPCheck, error) {
	if botID == "" {
		return store.GCPCheck{}, nil
	}
	snap, err := s.c.Collection(colGCPChecks).Doc(botID).Get(ctx)
	if notFound(err) {
		return store.GCPCheck{}, nil
	}
	if err != nil {
		return store.GCPCheck{}, wrap("get GCP check of bot "+botID, err)
	}
	var d gcpCheckDoc
	if err := snap.DataTo(&d); err != nil {
		return store.GCPCheck{}, wrap("get GCP check of bot "+botID, err)
	}
	c := store.GCPCheck{
		RequestedAt: deref(d.RequestedAt), CheckedAt: deref(d.CheckedAt), Error: d.Error,
		TurnError: d.TurnError, TurnErrorAt: deref(d.TurnErrorAt),
	}
	for _, f := range d.Findings {
		c.Findings = append(c.Findings, store.GCPFinding{
			Service: f.Service, Field: f.Field, Resource: f.Resource,
			Missing: nonEmpty(f.Missing), Unneeded: nonEmpty(f.Unneeded), Error: f.Error,
		})
	}
	return c, nil
}

func nonEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}
