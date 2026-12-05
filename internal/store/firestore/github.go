package firestore

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	fs "cloud.google.com/go/firestore"

	"github.com/noi/sibot/internal/store"
)

// githubAppDoc holds the private key sealed with the master key
// (store.AppKeyAAD).
type githubAppDoc struct {
	AppID        int64     `firestore:"appId"`
	Slug         string    `firestore:"slug"`
	PrivateKey   []byte    `firestore:"privateKey"`
	KeyID        string    `firestore:"keyId"`
	KeyUpdatedAt time.Time `firestore:"keyUpdatedAt"`
	CreatedAt    time.Time `firestore:"createdAt"`
}

type repoDoc struct {
	ID             string `firestore:"id"`
	FullName       string `firestore:"fullName"`
	InstallationID int64  `firestore:"installationId"`
	Permission     string `firestore:"permission"`
	Branch         string `firestore:"branch"`
	Commit         string `firestore:"commit"`
	MountPath      string `firestore:"mountPath"`
}

func (s *Store) githubRef() *fs.DocumentRef { return s.c.Collection(colConfig).Doc("githubApp") }

// reposInUse counts the repositories of live bots. Reading every bot in the
// transaction makes a concurrent SetRepositories retry rather than slip in.
func (s *Store) reposInUse(tx *fs.Transaction) (int, error) {
	snaps, err := tx.Documents(s.c.Collection(colBots)).GetAll()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, snap := range snaps {
		var d botDoc
		if err := snap.DataTo(&d); err != nil {
			return 0, err
		}
		if !d.Deleted {
			n += len(d.Repositories)
		}
	}
	return n, nil
}

func (s *Store) SaveGitHubApp(ctx context.Context, app store.GitHubApp, privateKey []byte) error {
	op := fmt.Sprintf("save GitHub App %d", app.AppID)
	if s.key == nil {
		return fmt.Errorf("store: %s: %w", op, store.ErrNoKey)
	}
	if app.AppID <= 0 || len(privateKey) == 0 {
		return fmt.Errorf("store: %s: ID and key are required", op)
	}
	sealed := s.key.Seal(privateKey, store.AppKeyAAD(app.AppID))
	return s.tx(ctx, op, func(_ context.Context, tx *fs.Transaction) error {
		now := s.nowMs()
		d := githubAppDoc{AppID: app.AppID, Slug: app.Slug, PrivateKey: sealed, KeyID: s.key.ID(), KeyUpdatedAt: now, CreatedAt: now}
		snap, err := tx.Get(s.githubRef())
		if err != nil && !notFound(err) {
			return err
		}
		if err == nil {
			var cur githubAppDoc
			if err := snap.DataTo(&cur); err != nil {
				return err
			}
			if cur.AppID == app.AppID {
				d.CreatedAt = cur.CreatedAt
			} else {
				n, err := s.reposInUse(tx)
				if err != nil {
					return err
				}
				if n > 0 {
					return fmt.Errorf("%d repositories bound through App %d: %w", n, cur.AppID, store.ErrInUse)
				}
			}
		}
		return tx.Set(s.githubRef(), d)
	})
}

func (s *Store) githubApp(ctx context.Context, op string) (githubAppDoc, error) {
	snap, err := s.githubRef().Get(ctx)
	if err != nil {
		return githubAppDoc{}, wrap(op, err)
	}
	var d githubAppDoc
	if err := snap.DataTo(&d); err != nil {
		return githubAppDoc{}, wrap(op, err)
	}
	return d, nil
}

func (s *Store) GetGitHubApp(ctx context.Context) (store.GitHubApp, error) {
	d, err := s.githubApp(ctx, "get GitHub App")
	if err != nil {
		return store.GitHubApp{}, err
	}
	return store.GitHubApp{AppID: d.AppID, Slug: d.Slug, KeyUpdatedAt: d.KeyUpdatedAt, CreatedAt: d.CreatedAt}, nil
}

func (s *Store) GetGitHubAppKey(ctx context.Context) (int64, []byte, error) {
	if s.key == nil {
		return 0, nil, fmt.Errorf("store: get GitHub App key: %w", store.ErrNoKey)
	}
	d, err := s.githubApp(ctx, "get GitHub App key")
	if err != nil {
		return 0, nil, err
	}
	key, err := s.key.Open(d.PrivateKey, store.AppKeyAAD(d.AppID))
	if err != nil {
		return 0, nil, fmt.Errorf("store: open key of GitHub App %d: %w", d.AppID, err)
	}
	return d.AppID, key, nil
}

func (s *Store) DeleteGitHubApp(ctx context.Context) error {
	return s.tx(ctx, "delete GitHub App", func(_ context.Context, tx *fs.Transaction) error {
		if _, err := tx.Get(s.githubRef()); err != nil {
			if notFound(err) {
				return store.ErrNotFound
			}
			return err
		}
		n, err := s.reposInUse(tx)
		if err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%d repositories bound: %w", n, store.ErrInUse)
		}
		return tx.Delete(s.githubRef())
	})
}

// SetRepositories keeps them sorted by full name, as ListRepositories
// returns them.
func (s *Store) SetRepositories(ctx context.Context, botID string, repos []store.Repository) error {
	op := "set repositories of bot " + botID
	docs := make([]repoDoc, len(repos))
	ids := map[string]bool{}
	for i, r := range repos {
		if r.ID == "" || r.FullName == "" {
			return fmt.Errorf("store: %s: a repository has no ID or name", op)
		}
		if ids[r.ID] {
			return fmt.Errorf("store: %s: %s is listed twice", op, r.ID)
		}
		ids[r.ID] = true
		docs[i] = repoDoc{ID: r.ID, FullName: r.FullName, InstallationID: r.InstallationID, Permission: r.Permission, Branch: r.Branch, Commit: r.Commit, MountPath: r.MountPath}
	}
	slices.SortFunc(docs, func(a, b repoDoc) int { return cmp.Compare(a.FullName, b.FullName) })
	for i := 1; i < len(docs); i++ {
		if docs[i].FullName == docs[i-1].FullName {
			return fmt.Errorf("store: %s: %s is listed twice", op, docs[i].FullName)
		}
	}
	if botID == "" {
		return fmt.Errorf("store: %s: %w", op, store.ErrNotFound)
	}
	ref := s.botRef(botID)
	return s.tx(ctx, op, func(_ context.Context, tx *fs.Transaction) error {
		if _, err := liveBot(tx, ref); err != nil {
			return err
		}
		if len(docs) > 0 {
			if _, err := tx.Get(s.githubRef()); notFound(err) {
				return errors.New("repositories need the GitHub App to be registered")
			} else if err != nil {
				return err
			}
		}
		return tx.Update(ref, []fs.Update{{Path: "repositories", Value: docs}, {Path: "updatedAt", Value: s.nowMs()}})
	})
}

func (s *Store) ListRepositories(ctx context.Context, botID string) ([]store.Repository, error) {
	d, err := s.anyBot(ctx, botID)
	if err != nil {
		return nil, wrap("list repositories of bot "+botID, err)
	}
	out := make([]store.Repository, len(d.Repositories))
	for i, r := range d.Repositories {
		out[i] = store.Repository{ID: r.ID, FullName: r.FullName, InstallationID: r.InstallationID, Permission: r.Permission, Branch: r.Branch, Commit: r.Commit, MountPath: r.MountPath}
	}
	return out, nil
}
