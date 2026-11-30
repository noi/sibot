package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// ErrInUse is returned when the GitHub App would be removed or replaced by
// another while a bot's repositories go through it.
var ErrInUse = errors.New("store: still in use")

// GitHubApp is sibot's one App. Its private key is kept apart, sealed, and
// read only with GetGitHubAppKey.
type GitHubApp struct {
	AppID int64
	Slug  string
	// Set by the store.
	KeyUpdatedAt, CreatedAt time.Time
}

func appKeyAAD(appID int64) string {
	return "github_app/" + strconv.FormatInt(appID, 10) + "/private_key"
}

// reposInUse counts the repositories of bots that aren't deleted.
func reposInUse(ctx context.Context, tx *sql.Tx) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, `
SELECT count(*) FROM bot_repositories r JOIN bots b ON b.id = r.bot_id WHERE b.deleted_at IS NULL`).Scan(&n)
	return n, err
}

// SaveGitHubApp registers the App, or replaces its slug and key. Replacing it
// with another App fails with ErrInUse while a bot has repositories: their
// installation IDs belong to the old App.
func (s *Store) SaveGitHubApp(ctx context.Context, app GitHubApp, privateKey []byte) error {
	op := fmt.Sprintf("save GitHub App %d", app.AppID)
	if s.key == nil {
		return fmt.Errorf("store: %s: %w", op, ErrNoKey)
	}
	if app.AppID <= 0 || len(privateKey) == 0 {
		return fmt.Errorf("store: %s: ID and key are required", op)
	}
	return s.tx(ctx, op, func(tx *sql.Tx) error {
		var cur int64
		err := tx.QueryRowContext(ctx, `SELECT app_id FROM github_app`).Scan(&cur)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && cur != app.AppID {
			n, err := reposInUse(ctx, tx)
			if err != nil {
				return err
			}
			if n > 0 {
				return fmt.Errorf("%d repositories bound through App %d: %w", n, cur, ErrInUse)
			}
		}
		now := s.nowMillis()
		_, err = tx.ExecContext(ctx, `
INSERT INTO github_app (id, app_id, slug, private_key, key_id, key_updated_at, created_at) VALUES (1, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
	app_id = excluded.app_id, slug = excluded.slug, private_key = excluded.private_key, key_id = excluded.key_id,
	key_updated_at = excluded.key_updated_at,
	created_at = CASE WHEN github_app.app_id = excluded.app_id THEN github_app.created_at ELSE excluded.created_at END`,
			app.AppID, app.Slug, s.key.Seal(privateKey, appKeyAAD(app.AppID)), s.key.ID(), now, now)
		return err
	})
}

// GetGitHubApp returns ErrNotFound when no App is registered.
func (s *Store) GetGitHubApp(ctx context.Context) (GitHubApp, error) {
	var (
		a                GitHubApp
		updated, created int64
	)
	err := s.db.QueryRowContext(ctx, `SELECT app_id, slug, key_updated_at, created_at FROM github_app`).
		Scan(&a.AppID, &a.Slug, &updated, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return GitHubApp{}, fmt.Errorf("store: get GitHub App: %w", ErrNotFound)
	}
	if err != nil {
		return GitHubApp{}, fmt.Errorf("store: get GitHub App: %w", err)
	}
	a.KeyUpdatedAt, a.CreatedAt = fromMillis(updated), fromMillis(created)
	return a, nil
}

// GetGitHubAppKey opens the App's private key. The App ID comes from the
// same row, so the two always match.
func (s *Store) GetGitHubAppKey(ctx context.Context) (appID int64, key []byte, err error) {
	if s.key == nil {
		return 0, nil, fmt.Errorf("store: get GitHub App key: %w", ErrNoKey)
	}
	var sealed []byte
	err = s.db.QueryRowContext(ctx, `SELECT app_id, private_key FROM github_app`).Scan(&appID, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, fmt.Errorf("store: get GitHub App key: %w", ErrNotFound)
	}
	if err != nil {
		return 0, nil, fmt.Errorf("store: get GitHub App key: %w", err)
	}
	key, err = s.key.Open(sealed, appKeyAAD(appID))
	if err != nil {
		return 0, nil, fmt.Errorf("store: open key of GitHub App %d: %w", appID, err)
	}
	return appID, key, nil
}

// DeleteGitHubApp forgets the App and its key. It refuses, with ErrInUse,
// while a bot that isn't deleted has repositories.
func (s *Store) DeleteGitHubApp(ctx context.Context) error {
	return s.tx(ctx, "delete GitHub App", func(tx *sql.Tx) error {
		n, err := reposInUse(ctx, tx)
		if err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%d repositories bound: %w", n, ErrInUse)
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM github_app`)
		return expectOne(res, err, "delete")
	})
}

// Repository is a GitHub repository a bot mounts in its sessions.
type Repository struct {
	ID string
	// FullName is "owner/name".
	FullName       string
	InstallationID int64
	// Permission is "read" or "write", on the repository's contents.
	Permission string
	// Branch or Commit, or neither for the default branch.
	Branch, Commit string
	// MountPath is empty for /workspace/<name>.
	MountPath string
}

// SetRepositories replaces the bot's repositories. Binding any needs the
// GitHub App to be registered.
func (s *Store) SetRepositories(ctx context.Context, botID string, repos []Repository) error {
	return s.tx(ctx, "set repositories of bot "+botID, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE bots SET updated_at = ? WHERE id = ? AND deleted_at IS NULL`, s.nowMillis(), botID)
		if err := expectOne(res, err, "touch bot"); err != nil {
			return err
		}
		if len(repos) > 0 {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM github_app`).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return errors.New("repositories need the GitHub App to be registered")
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM bot_repositories WHERE bot_id = ?`, botID); err != nil {
			return err
		}
		for _, r := range repos {
			if r.ID == "" || r.FullName == "" {
				return errors.New("a repository has no ID or name")
			}
			_, err := tx.ExecContext(ctx, `
INSERT INTO bot_repositories (bot_id, id, full_name, installation_id, permission, branch, commit_sha, mount_path)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, botID, r.ID, r.FullName, r.InstallationID, r.Permission, r.Branch, r.Commit, r.MountPath)
			if isUnique(err) {
				return fmt.Errorf("%s is listed twice", r.FullName)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) ListRepositories(ctx context.Context, botID string) ([]Repository, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, full_name, installation_id, permission, branch, commit_sha, mount_path
FROM bot_repositories WHERE bot_id = ? ORDER BY full_name`, botID)
	if err != nil {
		return nil, fmt.Errorf("store: list repositories of bot %s: %w", botID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []Repository
	for rows.Next() {
		var r Repository
		if err := rows.Scan(&r.ID, &r.FullName, &r.InstallationID, &r.Permission, &r.Branch, &r.Commit, &r.MountPath); err != nil {
			return nil, fmt.Errorf("store: list repositories of bot %s: %w", botID, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list repositories of bot %s: %w", botID, err)
	}
	return out, nil
}
