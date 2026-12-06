package agent

import "context"

// Vaults keeps secrets a session uses without seeing them. A session lists
// the vaults it may use (CreateSessionInput.VaultIDs); for an
// environment-variable credential, the sandbox gets only a placeholder, and
// the API's egress proxy swaps in the real value on requests to the
// credential's hosts.
type Vaults interface {
	CreateVault(ctx context.Context, def VaultDef) (Vault, error)
	// DeleteVault removes the vault and its credentials for good.
	DeleteVault(ctx context.Context, id string) error
	CreateEnvCredential(ctx context.Context, vaultID string, def EnvCredentialDef) (Credential, error)
	UpdateEnvCredential(ctx context.Context, vaultID, id string, upd EnvCredentialUpdate) (Credential, error)
	DeleteCredential(ctx context.Context, vaultID, id string) error
}

type VaultDef struct {
	Name     string
	Metadata map[string]string
}

type Vault struct {
	ID   string
	Name string
}

// EnvCredentialDef is a secret the sandbox sees as the environment variable
// EnvVar.
type EnvCredentialDef struct {
	Name string
	// EnvVar can't be changed after the credential is made.
	EnvVar string
	Secret string
	// AllowedHosts are the hosts the secret is substituted on: bare
	// hostnames, IPv4 addresses or "*." wildcards, at most 16. The
	// environment must allow them too.
	AllowedHosts []string
	Metadata     map[string]string
}

// EnvCredentialUpdate changes only what it sets.
type EnvCredentialUpdate struct {
	Secret string
	// AllowedHosts, when not nil, replaces the whole list.
	AllowedHosts []string
}

type Credential struct {
	ID           string
	VaultID      string
	Name         string
	AllowedHosts []string
}
