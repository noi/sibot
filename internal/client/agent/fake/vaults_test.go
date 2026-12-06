package fake_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/agent/fake"
)

func TestVaults(t *testing.T) {
	ctx := context.Background()
	c := fake.New()
	v, err := c.CreateVault(ctx, agent.VaultDef{Name: "v"})
	if err != nil {
		t.Fatal(err)
	}
	cr, err := c.CreateEnvCredential(ctx, v.ID, agent.EnvCredentialDef{EnvVar: "TOKEN", Secret: "s1", AllowedHosts: []string{"a.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	// An empty update changes nothing; the hosts are replaced as a whole.
	if _, err := c.UpdateEnvCredential(ctx, v.ID, cr.ID, agent.EnvCredentialUpdate{}); err != nil {
		t.Fatal(err)
	}
	got, err := c.UpdateEnvCredential(ctx, v.ID, cr.ID, agent.EnvCredentialUpdate{AllowedHosts: []string{"b.example.com"}})
	if err != nil || !slices.Equal(got.AllowedHosts, []string{"b.example.com"}) {
		t.Fatalf("UpdateEnvCredential = %+v, %v", got, err)
	}
	if held := c.Vaults()[v.ID].Credentials[cr.ID]; held.Secret != "s1" || held.EnvVar != "TOKEN" {
		t.Errorf("credential = %+v, want secret and env var kept", held)
	}

	if err := c.DeleteCredential(ctx, v.ID, cr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateEnvCredential(ctx, v.ID, cr.ID, agent.EnvCredentialUpdate{Secret: "s2"}); !errors.Is(err, agent.ErrNotFound) {
		t.Errorf("update after delete: err = %v, want ErrNotFound", err)
	}
	if err := c.DeleteVault(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if n := len(c.Vaults()); n != 0 {
		t.Errorf("%d vaults left", n)
	}
}

func TestCreateSessionKeepsVaultIDs(t *testing.T) {
	c := fake.New()
	s, err := c.CreateSession(context.Background(), agent.CreateSessionInput{VaultIDs: []string{"vlt_1"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.SessionInput(s.ID).VaultIDs; !slices.Equal(got, []string{"vlt_1"}) {
		t.Errorf("VaultIDs = %v", got)
	}
}
