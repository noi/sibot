package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// ErrInUse is returned by DeleteGitHubApp while a bot still uses the App.
var ErrInUse = errors.New("store: still in use")

// GitHubApp is a registered App. Its private key is kept apart, sealed, and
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

// SaveGitHubApp adds the App or replaces its slug and key.
func (s *Store) SaveGitHubApp(ctx context.Context, app GitHubApp, privateKey []byte) error {
	if s.key == nil {
		return fmt.Errorf("store: save GitHub App %d: %w", app.AppID, ErrNoKey)
	}
	if app.AppID <= 0 || len(privateKey) == 0 {
		return fmt.Errorf("store: save GitHub App %d: ID and key are required", app.AppID)
	}
	now := s.nowMillis()
	_, err := s.db.ExecContext(ctx, `
INSERT INTO github_apps (app_id, slug, private_key, key_id, key_updated_at, created_at) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (app_id) DO UPDATE SET
	slug = excluded.slug, private_key = excluded.private_key, key_id = excluded.key_id,
	key_updated_at = excluded.key_updated_at`,
		app.AppID, app.Slug, s.key.Seal(privateKey, appKeyAAD(app.AppID)), s.key.ID(), now, now)
	if err != nil {
		return fmt.Errorf("store: save GitHub App %d: %w", app.AppID, err)
	}
	return nil
}

func (s *Store) GetGitHubApp(ctx context.Context, appID int64) (GitHubApp, error) {
	a, err := scanApp(s.db.QueryRowContext(ctx, `SELECT app_id, slug, key_updated_at, created_at FROM github_apps WHERE app_id = ?`, appID))
	if errors.Is(err, sql.ErrNoRows) {
		return GitHubApp{}, fmt.Errorf("store: get GitHub App %d: %w", appID, ErrNotFound)
	}
	if err != nil {
		return GitHubApp{}, fmt.Errorf("store: get GitHub App %d: %w", appID, err)
	}
	return a, nil
}

func (s *Store) ListGitHubApps(ctx context.Context) ([]GitHubApp, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT app_id, slug, key_updated_at, created_at FROM github_apps ORDER BY app_id`)
	if err != nil {
		return nil, fmt.Errorf("store: list GitHub Apps: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []GitHubApp
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list GitHub Apps: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list GitHub Apps: %w", err)
	}
	return out, nil
}

func scanApp(r scanner) (GitHubApp, error) {
	var (
		a                GitHubApp
		updated, created int64
	)
	if err := r.Scan(&a.AppID, &a.Slug, &updated, &created); err != nil {
		return GitHubApp{}, err
	}
	a.KeyUpdatedAt, a.CreatedAt = fromMillis(updated), fromMillis(created)
	return a, nil
}

// GetGitHubAppKey opens the App's private key.
func (s *Store) GetGitHubAppKey(ctx context.Context, appID int64) ([]byte, error) {
	if s.key == nil {
		return nil, fmt.Errorf("store: get key of GitHub App %d: %w", appID, ErrNoKey)
	}
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT private_key FROM github_apps WHERE app_id = ?`, appID).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("store: get key of GitHub App %d: %w", appID, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("store: get key of GitHub App %d: %w", appID, err)
	}
	key, err := s.key.Open(sealed, appKeyAAD(appID))
	if err != nil {
		return nil, fmt.Errorf("store: open key of GitHub App %d: %w", appID, err)
	}
	return key, nil
}

// DeleteGitHubApp forgets the App and its key. It refuses, with ErrInUse,
// while a bot that isn't deleted still uses it.
func (s *Store) DeleteGitHubApp(ctx context.Context, appID int64) error {
	return s.tx(ctx, fmt.Sprintf("delete GitHub App %d", appID), func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM bots WHERE github_app_id = ? AND deleted_at IS NULL`, appID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%d bots: %w", n, ErrInUse)
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM github_apps WHERE app_id = ?`, appID)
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

// SetRepositories replaces the bot's repositories and the App they come
// through; appID 0 means none, and then there must be no repositories.
func (s *Store) SetRepositories(ctx context.Context, botID string, appID int64, repos []Repository) error {
	if appID == 0 && len(repos) > 0 {
		return fmt.Errorf("store: set repositories of bot %s: repositories need an App", botID)
	}
	return s.tx(ctx, "set repositories of bot "+botID, func(tx *sql.Tx) error {
		app := sql.NullInt64{Int64: appID, Valid: appID != 0}
		res, err := tx.ExecContext(ctx, `UPDATE bots SET github_app_id = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
			app, s.nowMillis(), botID)
		if err := expectOne(res, err, "set app"); err != nil {
			return err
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
