// Package repos lets bots mount GitHub repositories in their sessions
// through sibot's GitHub App: it registers the App, checks a bot's
// repositories against what the App is installed on, and hands each session tokens that
// reach only one repository each, with the permission the bot was given,
// renewing them on the running session.
package repos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/client/repo"
	"github.com/noi/sibot/internal/store"
)

// Store is the part of *store.Store repos uses.
type Store interface {
	ListRepositories(ctx context.Context, botID string) ([]store.Repository, error)
	SetRepositories(ctx context.Context, botID string, repos []store.Repository) error
	SaveGitHubApp(ctx context.Context, app store.GitHubApp, privateKey []byte) error
	GetGitHubApp(ctx context.Context) (store.GitHubApp, error)
	GetGitHubAppKey(ctx context.Context) (int64, []byte, error)
	DeleteGitHubApp(ctx context.Context) error
}

var _ Store = (*store.Store)(nil)

// ErrInvalid wraps every validation error.
var ErrInvalid = errors.New("invalid")

const (
	githubURL = "https://github.com/"
	// maxRepos bounds a bot's repositories: each one is cloned into every
	// session and gets a token minted before every turn.
	maxRepos = 20
)

type Service struct {
	store Store
	gh    repo.Client
	agent agent.Client
	log   *slog.Logger
}

func New(st Store, gh repo.Client, ag agent.Client, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{store: st, gh: gh, agent: ag, log: log}
}

// App is the registered App with what GitHub says about it now.
type App struct {
	store.GitHubApp
	Installations []repo.Installation
	// Error says why the installations couldn't be read.
	Error string
}

func (s *Service) creds(ctx context.Context) (repo.Credentials, error) {
	id, key, err := s.store.GetGitHubAppKey(ctx)
	if err != nil {
		return repo.Credentials{}, err
	}
	return repo.Credentials{AppID: id, PrivateKey: key}, nil
}

// SaveApp registers the App, replaces its key, or replaces it with another
// App, after GitHub accepts the key for that App. Another App is refused with
// store.ErrInUse while a bot has repositories.
func (s *Service) SaveApp(ctx context.Context, appID int64, privateKey []byte) (App, error) {
	if appID <= 0 {
		return App{}, fmt.Errorf("%w: App ID %d", ErrInvalid, appID)
	}
	cr := repo.Credentials{AppID: appID, PrivateKey: privateKey}
	a, err := s.gh.GetApp(ctx, cr)
	if errors.Is(err, repo.ErrBadKey) || errors.Is(err, repo.ErrNotFound) {
		return App{}, fmt.Errorf("%w: GitHub refused the key for App %d: %w", ErrInvalid, appID, err)
	}
	if err != nil {
		return App{}, err
	}
	if a.ID != appID {
		return App{}, fmt.Errorf("%w: the key belongs to App %d, not %d", ErrInvalid, a.ID, appID)
	}
	if err := s.store.SaveGitHubApp(ctx, store.GitHubApp{AppID: appID, Slug: a.Slug}, privateKey); err != nil {
		return App{}, err
	}
	return s.App(ctx)
}

// App reads the App's installations from GitHub; a failure is in App.Error.
// It returns store.ErrNotFound when no App is registered.
func (s *Service) App(ctx context.Context) (App, error) {
	a, err := s.store.GetGitHubApp(ctx)
	if err != nil {
		return App{}, err
	}
	out := App{GitHubApp: a, Installations: []repo.Installation{}}
	cr, err := s.creds(ctx)
	if err == nil {
		out.Installations, err = s.gh.ListInstallations(ctx, cr)
	}
	if err != nil {
		out.Error = err.Error()
	}
	return out, nil
}

// RemoveApp forgets the App and its key; store.ErrInUse while a bot has
// repositories.
func (s *Service) RemoveApp(ctx context.Context) error {
	return s.store.DeleteGitHubApp(ctx)
}

var (
	branchRE = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
	commitRE = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
)

// SetRepositories replaces the bot's repositories after checking each
// against the App's installations as GitHub reports them now: the App must
// be installed on it, and allowed the permission asked for.
func (s *Service) SetRepositories(ctx context.Context, botID string, rs []store.Repository) error {
	if len(rs) == 0 {
		return s.store.SetRepositories(ctx, botID, nil)
	}
	if len(rs) > maxRepos {
		return fmt.Errorf("%w: at most %d repositories", ErrInvalid, maxRepos)
	}
	app, err := s.App(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("%w: repositories need the GitHub App, and none is registered", ErrInvalid)
	}
	if err != nil {
		return err
	}
	if app.Error != "" {
		return fmt.Errorf("can't check the repositories: %s", app.Error)
	}
	mounts := map[string]string{}
	for i, r := range rs {
		inst := slices.IndexFunc(app.Installations, func(in repo.Installation) bool { return in.ID == r.InstallationID })
		switch {
		case inst < 0:
			return fmt.Errorf("%w: %s: App %s has no installation %d", ErrInvalid, r.FullName, app.Slug, r.InstallationID)
		case !slices.Contains(app.Installations[inst].Repositories, r.FullName):
			return fmt.Errorf("%w: App %s isn't installed on %s", ErrInvalid, app.Slug, r.FullName)
		case r.Permission != string(repo.Read) && r.Permission != string(repo.Write):
			return fmt.Errorf("%w: %s: permission %q", ErrInvalid, r.FullName, r.Permission)
		case !app.Installations[inst].Contents.Allows(repo.Permission(r.Permission)):
			return fmt.Errorf("%w: %s: App %s may only read contents there", ErrInvalid, r.FullName, app.Slug)
		case r.Branch != "" && r.Commit != "":
			return fmt.Errorf("%w: %s: a branch or a commit, not both", ErrInvalid, r.FullName)
		case r.Branch != "" && (!branchRE.MatchString(r.Branch) || strings.Contains(r.Branch, "..")):
			return fmt.Errorf("%w: %s: branch %q", ErrInvalid, r.FullName, r.Branch)
		case r.Commit != "" && !commitRE.MatchString(r.Commit):
			return fmt.Errorf("%w: %s: commit %q isn't a SHA", ErrInvalid, r.FullName, r.Commit)
		case r.MountPath != "" && (!path.IsAbs(r.MountPath) || path.Clean(r.MountPath) != r.MountPath):
			return fmt.Errorf("%w: %s: mount path %q must be absolute and clean", ErrInvalid, r.FullName, r.MountPath)
		}
		mount := r.MountPath
		if mount == "" {
			mount = "/workspace/" + path.Base(r.FullName)
		}
		if other, ok := mounts[mount]; ok {
			return fmt.Errorf("%w: %s and %s would both be mounted at %s", ErrInvalid, other, r.FullName, mount)
		}
		mounts[mount] = r.FullName
		if rs[i].ID == "" {
			return fmt.Errorf("%w: %s has no ID", ErrInvalid, r.FullName)
		}
	}
	return s.store.SetRepositories(ctx, botID, rs)
}

// ForBot is what the bot with botID uses to mount its repositories.
func (s *Service) ForBot(botID string) *BotRepos {
	return &BotRepos{s: s, botID: botID}
}

// BotRepos mints the tokens of one bot's sessions. It reads the bot's
// repositories on every call, so a change applies to the next session, and
// a repository removed from the bot gets no new token: its session loses
// access when the last one expires.
type BotRepos struct {
	s     *Service
	botID string
}

func (b *BotRepos) bindings(ctx context.Context) ([]store.Repository, repo.Credentials, error) {
	rs, err := b.s.store.ListRepositories(ctx, b.botID)
	if err != nil || len(rs) == 0 {
		return nil, repo.Credentials{}, err
	}
	cr, err := b.s.creds(ctx)
	return rs, cr, err
}

func (b *BotRepos) mint(ctx context.Context, cr repo.Credentials, r store.Repository) (string, error) {
	tok, err := b.s.gh.CreateToken(ctx, cr, r.InstallationID, []string{r.FullName}, repo.Permission(r.Permission))
	if err != nil {
		return "", fmt.Errorf("token for %s: %w", r.FullName, err)
	}
	return tok.Value, nil
}

// SessionResources are the repositories to mount in a new session, each
// with its own fresh token.
func (b *BotRepos) SessionResources(ctx context.Context) ([]agent.RepoResource, error) {
	rs, cr, err := b.bindings(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]agent.RepoResource, 0, len(rs))
	for _, r := range rs {
		tok, err := b.mint(ctx, cr, r)
		if err != nil {
			return nil, err
		}
		out = append(out, agent.RepoResource{URL: githubURL + r.FullName, Token: tok, MountPath: r.MountPath, Branch: r.Branch, Commit: r.Commit})
	}
	return out, nil
}

// Refresh gives the session's repositories fresh tokens. A repository the
// bot no longer has is left to expire.
func (b *BotRepos) Refresh(ctx context.Context, id agent.SessionID) error {
	rs, cr, err := b.bindings(ctx)
	if err != nil || len(rs) == 0 {
		// A session that mounted repositories the bot has since dropped
		// keeps them until their tokens expire.
		return err
	}
	mounted, err := b.s.agent.ListSessionResources(ctx, id)
	if err != nil {
		return err
	}
	var errs []error
	for _, m := range mounted {
		if m.Type != "github_repository" {
			continue
		}
		i := slices.IndexFunc(rs, func(r store.Repository) bool { return githubURL+r.FullName == m.URL })
		if i < 0 {
			b.s.log.InfoContext(ctx, "repos: not renewing the token of a repository the bot no longer has", "bot", b.botID, "session", id, "url", m.URL)
			continue
		}
		tok, err := b.mint(ctx, cr, rs[i])
		if err == nil {
			err = b.s.agent.UpdateResourceToken(ctx, id, m.ID, tok)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
