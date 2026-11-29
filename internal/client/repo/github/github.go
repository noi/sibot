// Package github implements repo.Client against the GitHub REST API with
// net/http alone: an App needs three endpoints, and a JWT signed with its
// key, which crypto/rsa does.
package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/noi/sibot/internal/client/repo"
)

var _ repo.Client = (*Client)(nil)

const (
	DefaultBaseURL = "https://api.github.com"
	apiVersion     = "2022-11-28"
	// GitHub allows at most 10 minutes; the margin covers clock drift.
	jwtLifetime = 9 * time.Minute
	jwtBackdate = time.Minute
	// maxResponse bounds what is read from GitHub.
	maxResponse = 4 << 20
)

type Config struct {
	// BaseURL defaults to DefaultBaseURL (GitHub Enterprise Server: https://host/api/v3).
	BaseURL    string
	HTTPClient *http.Client
	Now        func() time.Time
}

type Client struct {
	base string
	http *http.Client
	now  func() time.Time
}

func New(cfg Config) *Client {
	c := &Client{base: strings.TrimRight(cfg.BaseURL, "/"), http: cfg.HTTPClient, now: cfg.Now}
	if c.base == "" {
		c.base = DefaultBaseURL
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: 30 * time.Second}
	}
	if c.now == nil {
		c.now = time.Now
	}
	return c
}

func (c *Client) GetApp(ctx context.Context, cr repo.Credentials) (repo.App, error) {
	var a struct {
		ID   int64  `json:"id"`
		Slug string `json:"slug"`
	}
	if err := c.asApp(ctx, cr, http.MethodGet, "/app", nil, &a); err != nil {
		return repo.App{}, err
	}
	return repo.App{ID: a.ID, Slug: a.Slug}, nil
}

type installationJSON struct {
	ID      int64 `json:"id"`
	Account struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"account"`
	Permissions map[string]string `json:"permissions"`
}

// ListInstallations lists each installation's repositories with a token
// that may only read metadata.
func (c *Client) ListInstallations(ctx context.Context, cr repo.Credentials) ([]repo.Installation, error) {
	var out []repo.Installation
	for page := 1; ; page++ {
		var insts []installationJSON
		if err := c.asApp(ctx, cr, http.MethodGet, "/app/installations?per_page=100&page="+strconv.Itoa(page), nil, &insts); err != nil {
			return nil, err
		}
		for _, in := range insts {
			inst := repo.Installation{ID: in.ID, Account: in.Account.Login, AccountType: in.Account.Type, Contents: repo.Read}
			if in.Permissions["contents"] == "write" {
				inst.Contents = repo.Write
			}
			tok, err := c.token(ctx, cr, in.ID, map[string]any{"permissions": map[string]string{"metadata": "read"}})
			if err != nil {
				return nil, err
			}
			if inst.Repositories, err = c.repositories(ctx, tok.Value); err != nil {
				return nil, err
			}
			out = append(out, inst)
		}
		if len(insts) < 100 {
			return out, nil
		}
	}
}

func (c *Client) repositories(ctx context.Context, token string) ([]string, error) {
	var out []string
	for page := 1; ; page++ {
		var res struct {
			Repositories []struct {
				FullName string `json:"full_name"`
			} `json:"repositories"`
		}
		if err := c.do(ctx, "token "+token, http.MethodGet, "/installation/repositories?per_page=100&page="+strconv.Itoa(page), nil, &res); err != nil {
			return nil, err
		}
		for _, r := range res.Repositories {
			out = append(out, r.FullName)
		}
		if len(res.Repositories) < 100 {
			return out, nil
		}
	}
}

func (c *Client) CreateToken(ctx context.Context, cr repo.Credentials, installationID int64, repos []string, perm repo.Permission) (repo.Token, error) {
	if len(repos) == 0 {
		// An empty list would mean every repository of the installation.
		return repo.Token{}, errors.New("github: a token needs at least one repository")
	}
	names := make([]string, len(repos))
	for i, r := range repos {
		_, name, ok := strings.Cut(r, "/")
		if !ok || name == "" {
			return repo.Token{}, fmt.Errorf("github: repository %q is not owner/name", r)
		}
		names[i] = name
	}
	return c.token(ctx, cr, installationID, map[string]any{
		"repositories": names,
		"permissions":  map[string]string{"contents": string(perm), "metadata": "read"},
	})
}

func (c *Client) token(ctx context.Context, cr repo.Credentials, installationID int64, body map[string]any) (repo.Token, error) {
	var t struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	path := "/app/installations/" + strconv.FormatInt(installationID, 10) + "/access_tokens"
	if err := c.asApp(ctx, cr, http.MethodPost, path, body, &t); err != nil {
		return repo.Token{}, err
	}
	return repo.Token{Value: t.Token, ExpiresAt: t.ExpiresAt}, nil
}

func (c *Client) asApp(ctx context.Context, cr repo.Credentials, method, path string, body, out any) error {
	jwt, err := appJWT(cr, c.now())
	if err != nil {
		return err
	}
	return c.do(ctx, "Bearer "+jwt, method, path, body, out)
}

func (c *Client) do(ctx context.Context, auth, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("github %s %s: %w", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponse))
	if err != nil {
		return fmt.Errorf("github %s %s: %w", method, path, err)
	}
	if res.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := fmt.Sprintf("github %s %s: %d %s", method, path, res.StatusCode, e.Message)
		switch res.StatusCode {
		case http.StatusUnauthorized:
			return fmt.Errorf("%s: %w", msg, repo.ErrBadKey)
		case http.StatusNotFound:
			return fmt.Errorf("%s: %w", msg, repo.ErrNotFound)
		}
		return errors.New(msg)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("github %s %s: %w", method, path, err)
	}
	return nil
}

// appJWT is the App's own credential: an RS256 JWT, good for a few minutes,
// that can only mint installation tokens and read the App.
func appJWT(cr repo.Credentials, now time.Time) (string, error) {
	key, err := parseKey(cr.PrivateKey)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{
		"iat": now.Add(-jwtBackdate).Unix(),
		"exp": now.Add(jwtLifetime).Unix(),
		"iss": strconv.FormatInt(cr.AppID, 10),
	})
	if err != nil {
		return "", err
	}
	signing := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

// ParseKey checks that pemKey is an RSA private key, as GitHub hands out for
// an App (PKCS #1; PKCS #8 is accepted too).
func ParseKey(pemKey []byte) error {
	_, err := parseKey(pemKey)
	return err
}

func parseKey(pemKey []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemKey)
	if block == nil {
		return nil, fmt.Errorf("github: private key: no PEM block: %w", repo.ErrBadKey)
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("github: private key: %w: %w", repo.ErrBadKey, err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("github: private key isn't RSA: %w", repo.ErrBadKey)
	}
	return rk, nil
}
