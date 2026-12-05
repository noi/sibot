package gcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	"golang.org/x/oauth2/google"
	"google.golang.org/api/iamcredentials/v1"
	"google.golang.org/api/option"
)

const cloudPlatformScope = "https://www.googleapis.com/auth/cloud-platform"

// ImpersonatedADC mints identity tokens for the service account that
// Application Default Credentials impersonate, as made by
//
//	gcloud auth application-default login --impersonate-service-account=<email>
//
// The ADC file's source credentials (the person's own) call IAM Credentials'
// generateIdToken for that account, which needs
// roles/iam.serviceAccountTokenCreator on it and nothing else.
//
// Google's idtoken packages do this too, but the one in cloud.google.com/go/auth
// (v0.24) sends the request without the source credentials, and the one in
// google.golang.org/api reaches a test server only with authentication
// turned off; this is short enough to own.
type ImpersonatedADC struct {
	// endpoint replaces IAM Credentials' in tests.
	endpoint string
}

// IdentityToken returns a Google-signed ID token for the impersonated
// service account with audience as aud and the account's email in it, which
// federation rules match on. Each call reads the ADC file and mints a fresh
// token.
func (a ImpersonatedADC) IdentityToken(ctx context.Context, audience string) (string, error) {
	creds, err := google.FindDefaultCredentials(ctx, cloudPlatformScope)
	if err != nil {
		return "", fmt.Errorf("gcp: identity token: %w", err)
	}
	var f struct {
		Type              string          `json:"type"`
		ImpersonationURL  string          `json:"service_account_impersonation_url"`
		Delegates         []string        `json:"delegates"`
		SourceCredentials json.RawMessage `json:"source_credentials"`
	}
	if len(creds.JSON) > 0 {
		if err := json.Unmarshal(creds.JSON, &f); err != nil {
			return "", fmt.Errorf("gcp: identity token: read Application Default Credentials: %w", err)
		}
	}
	if f.Type != string(google.ImpersonatedServiceAccount) {
		return "", errors.New("gcp: identity token: Application Default Credentials don't impersonate a service account; " +
			"run gcloud auth application-default login --impersonate-service-account=<email>")
	}
	// .../serviceAccounts/<email>:generateAccessToken
	account, _, _ := strings.Cut(path.Base(f.ImpersonationURL), ":")
	if !strings.Contains(account, "@") {
		return "", fmt.Errorf("gcp: identity token: no service account in service_account_impersonation_url %q", f.ImpersonationURL)
	}
	var src struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(f.SourceCredentials, &src); err != nil {
		return "", fmt.Errorf("gcp: identity token: read source_credentials: %w", err)
	}
	t := google.CredentialsType(src.Type)
	if t != google.AuthorizedUser && t != google.ServiceAccount {
		return "", fmt.Errorf("gcp: identity token: source_credentials of type %q; want %s or %s", src.Type, google.AuthorizedUser, google.ServiceAccount)
	}
	source, err := google.CredentialsFromJSONWithTypeAndParams(ctx, f.SourceCredentials, t, google.CredentialsParams{Scopes: []string{cloudPlatformScope}})
	if err != nil {
		return "", fmt.Errorf("gcp: identity token: source credentials: %w", err)
	}
	opts := []option.ClientOption{option.WithTokenSource(source.TokenSource)}
	if a.endpoint != "" {
		opts = append(opts, option.WithEndpoint(a.endpoint))
	}
	svc, err := iamcredentials.NewService(ctx, opts...)
	if err != nil {
		return "", fmt.Errorf("gcp: identity token: %w", err)
	}
	delegates := make([]string, len(f.Delegates))
	for i, d := range f.Delegates {
		delegates[i] = serviceAccountName(d)
	}
	res, err := svc.Projects.ServiceAccounts.GenerateIdToken(serviceAccountName(account), &iamcredentials.GenerateIdTokenRequest{
		Audience:     audience,
		IncludeEmail: true,
		Delegates:    delegates,
	}).Context(ctx).Do()
	if err != nil {
		return "", fmt.Errorf("gcp: identity token for %s: %w", account, err)
	}
	if res.Token == "" {
		return "", fmt.Errorf("gcp: identity token for %s: empty", account)
	}
	return res.Token, nil
}

// serviceAccountName is IAM Credentials' resource name for a service
// account given by email (gcloud writes delegates as either).
func serviceAccountName(account string) string {
	if strings.HasPrefix(account, "projects/") {
		return account
	}
	return "projects/-/serviceAccounts/" + account
}
