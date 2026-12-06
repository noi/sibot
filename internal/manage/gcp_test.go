package manage

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/gcpaccess"
	"github.com/noi/sibot/internal/store"
)

const testSA = "investigate@sa-project.iam.gserviceaccount.com"

func gcpSettings(logging, bigquery bool) store.GCPSettings {
	return store.GCPSettings{ServiceAccount: testSA, Services: map[string]store.GCPService{
		"logging":  {Enabled: logging, Settings: map[string][]string{"projects": {"logs-p"}}},
		"bigquery": {Enabled: bigquery, Settings: map[string][]string{"job_project": {"jobs-p"}, "data_projects": {"data-p"}}},
	}}
}

func envHosts(t *testing.T, s *Service, id string) []string {
	t.Helper()
	n, err := s.Networking(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return n.AllowedHosts
}

func TestSetGCP(t *testing.T) {
	ctx := context.Background()
	s, st, api := newService(t)
	b := create(t, s, "alpha")
	if err := s.SetNetworking(ctx, b.ID, agent.Networking{Type: agent.Limited, AllowedHosts: []string{"api.example.com"}}); err != nil {
		t.Fatal(err)
	}

	// A service account alone makes nothing.
	if n, err := s.SetGCP(ctx, b.ID, store.GCPSettings{ServiceAccount: testSA}); err != nil || n != 0 {
		t.Fatalf("SetGCP = %d, %v", n, err)
	}
	if len(api.Vaults()) != 0 {
		t.Error("a vault was made with every service off")
	}
	g, _ := st.GetGCP(ctx, b.ID)
	if g.ServiceAccount != testSA || g.CheckRequestedAt.IsZero() {
		t.Errorf("saved %+v", g)
	}

	// Logging on: a vault and a credential for its host.
	if _, err := s.SetGCP(ctx, b.ID, gcpSettings(true, false)); err != nil {
		t.Fatal(err)
	}
	g, _ = st.GetGCP(ctx, b.ID)
	vaults := api.Vaults()
	v, ok := vaults[g.VaultID]
	if !ok || len(vaults) != 1 || v.Name != "sibot-vault-"+b.ID || v.Metadata["sibot_bot_id"] != b.ID {
		t.Fatalf("vaults = %+v, saved %+v", vaults, g)
	}
	cr, ok := v.Credentials[g.CredentialID]
	if !ok || cr.EnvVar != gcpaccess.EnvVar || cr.Secret != gcpaccess.UnsetToken || !reflect.DeepEqual(cr.AllowedHosts, []string{"logging.googleapis.com"}) {
		t.Errorf("credential = %+v", cr)
	}
	if got := envHosts(t, s, b.ID); !reflect.DeepEqual(got, []string{"api.example.com", "logging.googleapis.com"}) {
		t.Errorf("environment hosts = %v", got)
	}
	if !g.RevokedAt.IsZero() {
		t.Error("turning a service on revoked access")
	}

	// BigQuery too: the same credential, one more host.
	if _, err := s.SetGCP(ctx, b.ID, gcpSettings(true, true)); err != nil {
		t.Fatal(err)
	}
	g2, _ := st.GetGCP(ctx, b.ID)
	cr = api.Vaults()[g.VaultID].Credentials[g.CredentialID]
	if g2.CredentialID != g.CredentialID || !reflect.DeepEqual(cr.AllowedHosts, []string{"logging.googleapis.com", "bigquery.googleapis.com"}) {
		t.Errorf("credential = %+v, saved %+v", cr, g2)
	}

	// The environment's own editor can't drop an enabled service's host.
	if err := s.SetNetworking(ctx, b.ID, agent.Networking{Type: agent.Limited, AllowedHosts: []string{"api.example.com"}}); err != nil {
		t.Fatal(err)
	}
	if got := envHosts(t, s, b.ID); !reflect.DeepEqual(got, []string{"api.example.com", "logging.googleapis.com", "bigquery.googleapis.com"}) {
		t.Errorf("environment hosts after an edit = %v", got)
	}

	// Logging off, with one turn running and one session idle: the running
	// turn is stopped.
	bs := st.Bot(b.ID)
	running, _ := api.CreateSession(ctx, agent.CreateSessionInput{})
	idle, _ := api.CreateSession(ctx, agent.CreateSessionInput{})
	api.SetSessionStatus(running.ID, agent.StatusRunning)
	for i, sid := range []agent.SessionID{running.ID, idle.ID} {
		if _, err := bs.CreateThread(ctx, store.ThreadKey{TeamID: "T", ChannelID: "C", RootTS: string(rune('1' + i))}, sid, "U"); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.SetGCP(ctx, b.ID, gcpSettings(false, true))
	if err != nil || n != 1 {
		t.Fatalf("SetGCP = %d, %v", n, err)
	}
	if got := api.Interrupts(); !reflect.DeepEqual(got, []agent.SessionID{running.ID}) {
		t.Errorf("interrupted %v, want only the running session", got)
	}
	g, _ = st.GetGCP(ctx, b.ID)
	if g.RevokedAt.IsZero() {
		t.Error("turning a service off didn't revoke")
	}
	cr = api.Vaults()[g.VaultID].Credentials[g.CredentialID]
	if !reflect.DeepEqual(cr.AllowedHosts, []string{"bigquery.googleapis.com"}) {
		t.Errorf("credential hosts = %v", cr.AllowedHosts)
	}
	if got := envHosts(t, s, b.ID); !reflect.DeepEqual(got, []string{"api.example.com", "bigquery.googleapis.com"}) {
		t.Errorf("environment hosts = %v", got)
	}

	// Everything off: the credential goes, the vault stays, the settings
	// are kept.
	if _, err := s.SetGCP(ctx, b.ID, gcpSettings(false, false)); err != nil {
		t.Fatal(err)
	}
	g, _ = st.GetGCP(ctx, b.ID)
	if v := api.Vaults()[g.VaultID]; g.CredentialID != "" || len(v.Credentials) != 0 {
		t.Errorf("credential left: saved %+v, vault %+v", g, v)
	}
	if got := g.Services["bigquery"].Settings["job_project"]; !slices.Equal(got, []string{"jobs-p"}) {
		t.Errorf("settings of a disabled service = %v", got)
	}
	if got := envHosts(t, s, b.ID); !reflect.DeepEqual(got, []string{"api.example.com"}) {
		t.Errorf("environment hosts = %v", got)
	}

	// And on again: a new credential in the same vault.
	if _, err := s.SetGCP(ctx, b.ID, gcpSettings(true, false)); err != nil {
		t.Fatal(err)
	}
	g2, _ = st.GetGCP(ctx, b.ID)
	if g2.VaultID != g.VaultID || g2.CredentialID == "" || len(api.Vaults()) != 1 {
		t.Errorf("after turning on again: %+v", g2)
	}

	// Deleting the bot deletes its vault.
	if err := s.Delete(ctx, b.ID, false); err != nil {
		t.Fatal(err)
	}
	if len(api.Vaults()) != 0 {
		t.Error("the vault outlived its bot")
	}
}

func TestSetGCPInvalid(t *testing.T) {
	ctx := context.Background()
	s, _, api := newService(t)
	b := create(t, s, "alpha")
	bad := gcpSettings(true, false)
	bad.ServiceAccount = ""
	if _, err := s.SetGCP(ctx, b.ID, bad); !errors.Is(err, ErrInvalid) {
		t.Errorf("a service on without an account: err = %v", err)
	}
	if _, err := s.SetGCP(ctx, store.NewBotID(), gcpSettings(true, false)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown bot: err = %v", err)
	}
	if len(api.Vaults()) != 0 {
		t.Error("a refused save made a vault")
	}
	if err := s.RecheckGCP(ctx, b.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("a check without an account: err = %v", err)
	}
}

func TestSetGCPRetriesAfterFailure(t *testing.T) {
	ctx := context.Background()
	s, st, api := newService(t)
	b := create(t, s, "alpha")
	api.FailNextCreate("credential", errors.New("boom"))
	if _, err := s.SetGCP(ctx, b.ID, gcpSettings(true, false)); err == nil {
		t.Fatal("no error")
	}
	if g, _ := st.GetGCP(ctx, b.ID); g.AnyEnabled() || g.VaultID == "" {
		t.Errorf("after a failure partway: %+v", g)
	}
	if _, err := s.SetGCP(ctx, b.ID, gcpSettings(true, false)); err != nil {
		t.Fatal(err)
	}
	if g, _ := st.GetGCP(ctx, b.ID); !g.AnyEnabled() || g.CredentialID == "" || len(api.Vaults()) != 1 {
		t.Errorf("after the retry: %+v", g)
	}
}

func TestGCPSharing(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newService(t)
	a, b, c := create(t, s, "alpha"), create(t, s, "beta"), create(t, s, "gamma")
	for _, id := range []string{a.ID, b.ID} {
		if _, err := s.SetGCP(ctx, id, store.GCPSettings{ServiceAccount: testSA}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetGCP(ctx, c.ID, store.GCPSettings{ServiceAccount: "other-investigate@sa-project.iam.gserviceaccount.com"}); err != nil {
		t.Fatal(err)
	}
	st, err := s.GCP(ctx, a.ID)
	if err != nil || len(st.SharedWith) != 1 || st.SharedWith[0].Name != "beta" || !st.CheckPending {
		t.Errorf("GCP = %+v, %v", st, err)
	}
	if err := s.Delete(ctx, b.ID, false); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.GCP(ctx, a.ID); len(st.SharedWith) != 0 {
		t.Errorf("a deleted bot still shares: %+v", st.SharedWith)
	}
}
