// Package fake is an in-memory repo.Client for tests.
package fake

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/noi/sibot/internal/client/repo"
)

var _ repo.Client = (*Client)(nil)

// Minted is one token CreateToken handed out.
type Minted struct {
	AppID, InstallationID int64
	Repos                 []string
	Perm                  repo.Permission
	Token                 string
}

type Client struct {
	mu    sync.Mutex
	apps  map[int64]app
	seq   int
	mints []Minted
	now   func() time.Time
}

type app struct {
	key   []byte
	slug  string
	insts []repo.Installation
}

func New() *Client {
	return &Client{apps: map[int64]app{}, now: time.Now}
}

// AddApp makes an App that accepts key, installed as insts.
func (c *Client) AddApp(id int64, slug string, key []byte, insts ...repo.Installation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.apps[id] = app{key: key, slug: slug, insts: insts}
}

func (c *Client) auth(cr repo.Credentials) (app, error) {
	a, ok := c.apps[cr.AppID]
	if !ok {
		return app{}, fmt.Errorf("app %d: %w", cr.AppID, repo.ErrNotFound)
	}
	if !bytes.Equal(a.key, cr.PrivateKey) {
		return app{}, repo.ErrBadKey
	}
	return a, nil
}

func (c *Client) GetApp(_ context.Context, cr repo.Credentials) (repo.App, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.auth(cr)
	if err != nil {
		return repo.App{}, err
	}
	return repo.App{ID: cr.AppID, Slug: a.slug}, nil
}

func (c *Client) ListInstallations(_ context.Context, cr repo.Credentials) ([]repo.Installation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.auth(cr)
	if err != nil {
		return nil, err
	}
	return slices.Clone(a.insts), nil
}

// CreateToken checks what the real API checks: the repositories are in the
// installation and the App may grant perm there.
func (c *Client) CreateToken(_ context.Context, cr repo.Credentials, installationID int64, repos []string, perm repo.Permission) (repo.Token, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.auth(cr)
	if err != nil {
		return repo.Token{}, err
	}
	i := slices.IndexFunc(a.insts, func(in repo.Installation) bool { return in.ID == installationID })
	if i < 0 {
		return repo.Token{}, fmt.Errorf("installation %d: %w", installationID, repo.ErrNotFound)
	}
	inst := a.insts[i]
	if len(repos) == 0 || !inst.Contents.Allows(perm) {
		return repo.Token{}, fmt.Errorf("installation %d can't grant %s on %v", installationID, perm, repos)
	}
	for _, r := range repos {
		if !slices.Contains(inst.Repositories, r) {
			return repo.Token{}, fmt.Errorf("%s isn't in installation %d", r, installationID)
		}
	}
	c.seq++
	tok := "ghs_" + strconv.Itoa(c.seq)
	c.mints = append(c.mints, Minted{AppID: cr.AppID, InstallationID: installationID, Repos: slices.Clone(repos), Perm: perm, Token: tok})
	return repo.Token{Value: tok, ExpiresAt: c.now().Add(time.Hour)}, nil
}

func (c *Client) Mints() []Minted {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.mints)
}
