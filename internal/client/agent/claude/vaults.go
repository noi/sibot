package claude

import (
	"context"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"

	"github.com/noi/sibot/internal/client/agent"
)

var _ agent.Vaults = (*Client)(nil)

func (c *Client) CreateVault(ctx context.Context, def agent.VaultDef) (agent.Vault, error) {
	v, err := c.sdk.Beta.Vaults.New(ctx, anthropic.BetaVaultNewParams{DisplayName: def.Name, Metadata: def.Metadata})
	if err != nil {
		return agent.Vault{}, wrapErr("create vault "+def.Name, err)
	}
	return agent.Vault{ID: v.ID, Name: v.DisplayName}, nil
}

func (c *Client) DeleteVault(ctx context.Context, id string) error {
	_, err := c.sdk.Beta.Vaults.Delete(ctx, id, anthropic.BetaVaultDeleteParams{})
	return wrapErr("delete vault "+id, err)
}

func (c *Client) CreateEnvCredential(ctx context.Context, vaultID string, def agent.EnvCredentialDef) (agent.Credential, error) {
	p := anthropic.BetaVaultCredentialNewParams{
		Metadata: def.Metadata,
		Auth: anthropic.BetaVaultCredentialNewParamsAuthUnion{
			OfEnvironmentVariable: &anthropic.BetaManagedAgentsEnvironmentVariableCreateParams{
				SecretName:  def.EnvVar,
				SecretValue: def.Secret,
				Networking:  limitedHosts(def.AllowedHosts),
			},
		},
	}
	if def.Name != "" {
		p.DisplayName = param.NewOpt(def.Name)
	}
	cr, err := c.sdk.Beta.Vaults.Credentials.New(ctx, vaultID, p)
	if err != nil {
		return agent.Credential{}, wrapErr("create credential "+def.Name+" in vault "+vaultID, err)
	}
	return toCredential(cr), nil
}

func (c *Client) UpdateEnvCredential(ctx context.Context, vaultID, id string, upd agent.EnvCredentialUpdate) (agent.Credential, error) {
	auth := &anthropic.BetaManagedAgentsEnvironmentVariableUpdateParams{}
	if upd.Secret != "" {
		auth.SecretValue = param.NewOpt(upd.Secret)
	}
	if upd.AllowedHosts != nil {
		auth.Networking = limitedHosts(upd.AllowedHosts)
	}
	cr, err := c.sdk.Beta.Vaults.Credentials.Update(ctx, id, anthropic.BetaVaultCredentialUpdateParams{
		VaultID: vaultID,
		Auth:    anthropic.BetaVaultCredentialUpdateParamsAuthUnion{OfEnvironmentVariable: auth},
	})
	if err != nil {
		return agent.Credential{}, wrapErr("update credential "+id+" in vault "+vaultID, err)
	}
	return toCredential(cr), nil
}

func (c *Client) DeleteCredential(ctx context.Context, vaultID, id string) error {
	_, err := c.sdk.Beta.Vaults.Credentials.Delete(ctx, id, anthropic.BetaVaultCredentialDeleteParams{VaultID: vaultID})
	return wrapErr("delete credential "+id+" in vault "+vaultID, err)
}

// limitedHosts sets Type itself: the SDK's
// BetaManagedAgentsCredentialNetworkingParamsOfLimited has been seen to leave
// it out, which the API rejects with a 400.
func limitedHosts(hosts []string) anthropic.BetaManagedAgentsCredentialNetworkingParamsUnion {
	return anthropic.BetaManagedAgentsCredentialNetworkingParamsUnion{
		OfLimited: &anthropic.BetaManagedAgentsLimitedCredentialNetworkingParams{
			Type:         "limited",
			AllowedHosts: hosts,
		},
	}
}

func toCredential(cr *anthropic.BetaManagedAgentsCredential) agent.Credential {
	return agent.Credential{
		ID:           cr.ID,
		VaultID:      cr.VaultID,
		Name:         cr.DisplayName,
		AllowedHosts: cr.Auth.Networking.AllowedHosts,
	}
}
