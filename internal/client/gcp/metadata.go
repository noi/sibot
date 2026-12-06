// Package gcp holds sibot's Google Cloud clients other than Firestore's:
// the metadata server's tokens for the workload's service account (an
// identity token, which Anthropic's workload identity federation accepts in
// place of a stored key, and an access token), secrets from Secret Manager,
// access tokens minted for another service account through the IAM
// Credentials API, and permission checks through testIamPermissions.
package gcp

import (
	"context"
	"encoding/json"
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
	q := url.Values{"audience": {audience}, "format": {"full"}}
	body, err := m.get(ctx, "instance/service-accounts/default/identity?"+q.Encode())
	if err != nil {
		return "", fmt.Errorf("gcp: identity token from the metadata server: %w", err)
	}
	tok := strings.TrimSpace(string(body))
	if tok == "" {
		return "", fmt.Errorf("gcp: identity token from the metadata server: empty")
	}
	return tok, nil
}

// Token is an OAuth access token.
type Token struct {
	Value  string
	Expiry time.Time
}

// AccessToken returns an access token for the workload's service account,
// with the scopes the service account was given (cloud-platform on Cloud
// Run). The metadata server caches it and hands out the same one until
// shortly before it expires.
func (m Metadata) AccessToken(ctx context.Context) (Token, error) {
	body, err := m.get(ctx, "instance/service-accounts/default/token")
	if err != nil {
		return Token{}, fmt.Errorf("gcp: access token from the metadata server: %w", err)
	}
	var res struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return Token{}, fmt.Errorf("gcp: access token from the metadata server: %w", err)
	}
	if res.AccessToken == "" {
		return Token{}, fmt.Errorf("gcp: access token from the metadata server: empty")
	}
	return Token{Value: res.AccessToken, Expiry: time.Now().Add(time.Duration(res.ExpiresIn) * time.Second)}, nil
}

func (m Metadata) get(ctx context.Context, path string) ([]byte, error) {
	host := m.Host
	if host == "" {
		host = DefaultHost
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+"/computeMetadata/v1/"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	res, err := httpClient(m.HTTPClient).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", res.Status, strings.TrimSpace(string(body)))
	}
	return body, nil
}

func httpClient(c *http.Client) *http.Client {
	if c == nil {
		return &http.Client{Timeout: 10 * time.Second}
	}
	return c
}
