package claude

import (
	"context"
	"reflect"
	"testing"

	"github.com/noi/sibot/internal/client/agent"
)

const credentialJSON = `{"id":"vcrd_01","vault_id":"vlt_01","display_name":"gcp","type":"vault_credential",
  "auth":{"type":"environment_variable","secret_name":"GCP_ACCESS_TOKEN","networking":{"type":"limited","allowed_hosts":["logging.googleapis.com"]}}}`

func TestVaultCalls(t *testing.T) {
	c, reqs := stubAPI(t, map[string]string{
		"POST /v1/vaults":                              `{"id":"vlt_01","display_name":"sibot-vault-x","type":"vault"}`,
		"POST /v1/vaults/vlt_01/credentials":           credentialJSON,
		"POST /v1/vaults/vlt_01/credentials/vcrd_01":   credentialJSON,
		"DELETE /v1/vaults/vlt_01/credentials/vcrd_01": `{"id":"vcrd_01","type":"vault_credential_deleted"}`,
		"DELETE /v1/vaults/vlt_01":                     `{"id":"vlt_01","type":"vault_deleted"}`,
	})
	ctx := context.Background()

	v, err := c.CreateVault(ctx, agent.VaultDef{Name: "sibot-vault-x", Metadata: map[string]string{"sibot_bot_id": "x"}})
	if err != nil || v != (agent.Vault{ID: "vlt_01", Name: "sibot-vault-x"}) {
		t.Fatalf("CreateVault = %+v, %v", v, err)
	}
	assertJSON(t, reqs()[0].body, `{"display_name":"sibot-vault-x","metadata":{"sibot_bot_id":"x"}}`)

	cr, err := c.CreateEnvCredential(ctx, "vlt_01", agent.EnvCredentialDef{
		Name: "gcp", EnvVar: "GCP_ACCESS_TOKEN", Secret: "s1", AllowedHosts: []string{"logging.googleapis.com"},
	})
	want := agent.Credential{ID: "vcrd_01", VaultID: "vlt_01", Name: "gcp", AllowedHosts: []string{"logging.googleapis.com"}}
	if err != nil || !reflect.DeepEqual(cr, want) {
		t.Fatalf("CreateEnvCredential = %+v, %v", cr, err)
	}
	// networking.type must be on the wire: the API rejects the request without it.
	assertJSON(t, reqs()[1].body, `{"display_name":"gcp","auth":{"type":"environment_variable","secret_name":"GCP_ACCESS_TOKEN","secret_value":"s1",
	  "networking":{"type":"limited","allowed_hosts":["logging.googleapis.com"]}}}`)

	if _, err := c.UpdateEnvCredential(ctx, "vlt_01", "vcrd_01", agent.EnvCredentialUpdate{Secret: "s2"}); err != nil {
		t.Fatal(err)
	}
	assertJSON(t, reqs()[2].body, `{"auth":{"type":"environment_variable","secret_value":"s2"}}`)
	if _, err := c.UpdateEnvCredential(ctx, "vlt_01", "vcrd_01", agent.EnvCredentialUpdate{
		AllowedHosts: []string{"logging.googleapis.com", "bigquery.googleapis.com"},
	}); err != nil {
		t.Fatal(err)
	}
	assertJSON(t, reqs()[3].body, `{"auth":{"type":"environment_variable",
	  "networking":{"type":"limited","allowed_hosts":["logging.googleapis.com","bigquery.googleapis.com"]}}}`)

	if err := c.DeleteCredential(ctx, "vlt_01", "vcrd_01"); err != nil {
		t.Error(err)
	}
	if err := c.DeleteVault(ctx, "vlt_01"); err != nil {
		t.Error(err)
	}
	for _, r := range reqs() {
		if r.beta != betaHeader {
			t.Errorf("%s %s: anthropic-beta = %q, want %q", r.method, r.path, r.beta, betaHeader)
		}
	}
}

func TestCreateSessionWithVaults(t *testing.T) {
	c, reqs := stubAPI(t, map[string]string{"POST /v1/sessions": sessionJSON})
	_, err := c.CreateSession(context.Background(), agent.CreateSessionInput{
		Agent: agent.AgentRef{ID: "agent_01"}, EnvironmentID: "env_01", VaultIDs: []string{"vlt_01"},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, reqs()[0].body, `{"agent":{"id":"agent_01","type":"agent"},"environment_id":"env_01","vault_ids":["vlt_01"]}`)
}
