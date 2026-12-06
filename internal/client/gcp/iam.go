package gcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Default endpoints, replaced in tests.
const (
	IAMCredentialsURL  = "https://iamcredentials.googleapis.com"
	ResourceManagerURL = "https://cloudresourcemanager.googleapis.com"
)

// APIError is a Google API's error answer.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%d %s", e.Status, http.StatusText(e.Status))
	}
	return fmt.Sprintf("%d %s: %s", e.Status, http.StatusText(e.Status), e.Message)
}

// IsDenied reports whether err is a Google API refusing the caller (401,
// 403), as opposed to a failure to reach it.
func IsDenied(err error) bool {
	var e *APIError
	return errors.As(err, &e) && (e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden)
}

// Impersonator mints access tokens for other service accounts with the IAM
// Credentials API. The caller (Source's account) needs
// roles/iam.serviceAccountTokenCreator on each of them.
type Impersonator struct {
	Source TokenSource
	// BaseURL defaults to IAMCredentialsURL.
	BaseURL    string
	HTTPClient *http.Client
}

var serviceAccountEmail = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]@[a-z0-9.-]+\.iam\.gserviceaccount\.com$`)

// ValidServiceAccount reports whether email names a user-managed service
// account (name@project.iam.gserviceaccount.com), the only kind sibot
// impersonates.
func ValidServiceAccount(email string) bool { return serviceAccountEmail.MatchString(email) }

// GenerateAccessToken mints a token for the service account email with the
// scopes, lasting lifetime (at most an hour).
func (im Impersonator) GenerateAccessToken(ctx context.Context, email string, scopes []string, lifetime time.Duration) (Token, error) {
	if !ValidServiceAccount(email) {
		return Token{}, fmt.Errorf("gcp: %q is not a service account email (name@project.iam.gserviceaccount.com)", email)
	}
	if len(scopes) == 0 {
		return Token{}, errors.New("gcp: generate access token: no scopes")
	}
	op := "generate access token for " + email
	src, err := im.Source.Token(ctx)
	if err != nil {
		return Token{}, fmt.Errorf("gcp: %s: %w", op, err)
	}
	in := struct {
		Scope    []string `json:"scope"`
		Lifetime string   `json:"lifetime"`
	}{scopes, fmt.Sprintf("%ds", int(lifetime.Seconds()))}
	var out struct {
		AccessToken string    `json:"accessToken"`
		ExpireTime  time.Time `json:"expireTime"`
	}
	u := or(im.BaseURL, IAMCredentialsURL) + "/v1/projects/-/serviceAccounts/" + url.PathEscape(email) + ":generateAccessToken"
	if err := post(ctx, im.HTTPClient, im.Source, src.Value, u, in, &out); err != nil {
		return Token{}, fmt.Errorf("gcp: %s: %w", op, err)
	}
	if out.AccessToken == "" {
		return Token{}, fmt.Errorf("gcp: %s: empty token", op)
	}
	return Token{Value: out.AccessToken, Expiry: out.ExpireTime}, nil
}

// ResourceManager tests what a token's principal may do on projects.
type ResourceManager struct {
	// BaseURL defaults to ResourceManagerURL.
	BaseURL    string
	HTTPClient *http.Client
}

var projectID = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

// ValidProjectID reports whether id has the shape of a project ID (not a
// project number or name).
func ValidProjectID(id string) bool { return projectID.MatchString(id) }

// TestProjectPermissions returns which of perms the holder of token has on
// the project. A project the holder may see nothing of fails with an
// APIError (403) rather than coming back empty.
func (rm ResourceManager) TestProjectPermissions(ctx context.Context, token, project string, perms []string) ([]string, error) {
	if !ValidProjectID(project) {
		return nil, fmt.Errorf("gcp: %q is not a project ID", project)
	}
	op := "test permissions on project " + project
	in := struct {
		Permissions []string `json:"permissions"`
	}{perms}
	var out struct {
		Permissions []string `json:"permissions"`
	}
	u := or(rm.BaseURL, ResourceManagerURL) + "/v1/projects/" + url.PathEscape(project) + ":testIamPermissions"
	if err := post(ctx, rm.HTTPClient, nil, token, u, in, &out); err != nil {
		return nil, fmt.Errorf("gcp: %s: %w", op, err)
	}
	return out.Permissions, nil
}

// quotaProjecter is a TokenSource whose credentials name a project to bill
// (a user's Application Default Credentials).
type quotaProjecter interface {
	QuotaProject(ctx context.Context) string
}

func post(ctx context.Context, hc *http.Client, src TokenSource, token, u string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if q, ok := src.(quotaProjecter); ok {
		if p := q.QuotaProject(ctx); p != "" {
			req.Header.Set("X-Goog-User-Project", p)
		}
	}
	res, err := httpClient(hc).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		msg := strings.TrimSpace(string(data))
		if json.Unmarshal(data, &e) == nil && e.Error.Message != "" {
			msg = e.Error.Message
		}
		if len(msg) > 500 {
			msg = msg[:500] + "…"
		}
		return &APIError{Status: res.StatusCode, Message: msg}
	}
	return json.Unmarshal(data, out)
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
