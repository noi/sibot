// Package gcp holds sibot's Google Cloud clients other than Firestore's:
// identity tokens for a service account, which Anthropic's workload identity
// federation accepts in place of a stored key, from the metadata server on
// Cloud Run or from Application Default Credentials that impersonate the
// service account elsewhere; and secrets from Secret Manager.
package gcp

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultHost is the metadata server's; GCE_METADATA_HOST overrides it, as
// in Google's own libraries.
const DefaultHost = "metadata.google.internal"

type Metadata struct {
	// Host defaults to DefaultHost.
	Host       string
	HTTPClient *http.Client
}

// IdentityToken returns a Google-signed ID token for the workload's service
// account with audience as aud. format=full puts the email claim in it,
// which federation rules match on. Each call fetches a fresh token.
func (m Metadata) IdentityToken(ctx context.Context, audience string) (string, error) {
	host := m.Host
	if host == "" {
		host = DefaultHost
	}
	client := m.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	q := url.Values{"audience": {audience}, "format": {"full"}}
	u := "http://" + host + "/computeMetadata/v1/instance/service-accounts/default/identity?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("gcp: identity token from the metadata server: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return "", fmt.Errorf("gcp: identity token from the metadata server: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("gcp: identity token from the metadata server: %s: %s", res.Status, strings.TrimSpace(string(body)))
	}
	tok := strings.TrimSpace(string(body))
	if tok == "" {
		return "", fmt.Errorf("gcp: identity token from the metadata server: empty")
	}
	return tok, nil
}
