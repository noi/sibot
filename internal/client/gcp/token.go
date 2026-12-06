package gcp

import (
	"context"
	"fmt"
	"sync"
	"time"

	"cloud.google.com/go/auth"
	"cloud.google.com/go/auth/credentials"
)

// TokenSource gives the access token sibot itself calls Google APIs with.
type TokenSource interface {
	Token(ctx context.Context) (Token, error)
}

// ScopeCloudPlatform is the scope of sibot's own token: what it may do is
// limited by IAM, which grants it nothing but the token creator role on the
// service accounts it impersonates.
const ScopeCloudPlatform = "https://www.googleapis.com/auth/cloud-platform"

// DefaultTokenSource is the metadata server on Cloud Run (K_SERVICE is set)
// and Application Default Credentials elsewhere, both with a token cached
// until shortly before it expires.
func DefaultTokenSource(getenv func(string) string) TokenSource {
	if getenv("K_SERVICE") != "" {
		md := Metadata{Host: getenv("GCE_METADATA_HOST")}
		return &cached{fetch: md.AccessToken}
	}
	return &ADC{}
}

// ADC reads Application Default Credentials (gcloud auth
// application-default login, or GOOGLE_APPLICATION_CREDENTIALS) on first
// use. Their quota project, if any, is billed for the calls made with them.
type ADC struct {
	once  sync.Once
	creds *auth.Credentials
	err   error
}

func (a *ADC) load() error {
	a.once.Do(func() {
		a.creds, a.err = credentials.DetectDefault(&credentials.DetectOptions{Scopes: []string{ScopeCloudPlatform}})
		if a.err != nil {
			a.err = fmt.Errorf("gcp: Application Default Credentials: %w", a.err)
		}
	})
	return a.err
}

// Token is cached by the credentials until shortly before it expires.
func (a *ADC) Token(ctx context.Context) (Token, error) {
	if err := a.load(); err != nil {
		return Token{}, err
	}
	t, err := a.creds.Token(ctx)
	if err != nil {
		return Token{}, fmt.Errorf("gcp: token from Application Default Credentials: %w", err)
	}
	return Token{Value: t.Value, Expiry: t.Expiry}, nil
}

// QuotaProject is the project the credentials bill API calls to, or "".
func (a *ADC) QuotaProject(ctx context.Context) string {
	if a.load() != nil {
		return ""
	}
	p, _ := a.creds.QuotaProjectID(ctx)
	return p
}

// cached hands out the token fetch gave until a minute before it expires.
type cached struct {
	fetch func(context.Context) (Token, error)
	now   func() time.Time

	mu  sync.Mutex
	tok Token
}

func (c *cached) Token(ctx context.Context) (Token, error) {
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tok.Value != "" && now().Add(time.Minute).Before(c.tok.Expiry) {
		return c.tok, nil
	}
	t, err := c.fetch(ctx)
	if err != nil {
		return Token{}, err
	}
	c.tok = t
	return t, nil
}
