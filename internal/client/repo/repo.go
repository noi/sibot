// Package repo defines the interface to the code host (GitHub) in the app's
// own terms: a GitHub App's installations, and short-lived tokens for some
// of their repositories.
//
// The implementation lives in github/, and an in-memory one for tests in
// fake/.
package repo

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound = errors.New("repo: not found")
	// ErrBadKey means the host refused the App's private key, or it isn't one.
	ErrBadKey = errors.New("repo: the App's private key was refused")
)

// Credentials are a GitHub App's ID and private key (PEM).
type Credentials struct {
	AppID      int64
	PrivateKey []byte
}

type App struct {
	ID   int64
	Slug string
}

// Permission is what a token may do with a repository's contents.
type Permission string

const (
	Read  Permission = "read"
	Write Permission = "write"
)

// Allows reports whether p covers want.
func (p Permission) Allows(want Permission) bool {
	return p == Write || p == want
}

type Installation struct {
	ID          int64
	Account     string
	AccountType string // "Organization" or "User"
	// Contents is the most the App may do with the repositories' contents.
	Contents Permission
	// Repositories are "owner/name".
	Repositories []string
}

type Token struct {
	Value     string
	ExpiresAt time.Time
}

type Client interface {
	// GetApp checks the credentials and says which App they belong to.
	GetApp(ctx context.Context, c Credentials) (App, error)
	// ListInstallations returns where the App is installed, and the
	// repositories it can reach there.
	ListInstallations(ctx context.Context, c Credentials) ([]Installation, error)
	// CreateToken returns an installation token limited to repos ("owner/name",
	// all in that installation) and to perm on their contents.
	CreateToken(ctx context.Context, c Credentials, installationID int64, repos []string, perm Permission) (Token, error)
}
