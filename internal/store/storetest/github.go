package storetest

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/noi/sibot/internal/store"
)

func testGitHubApp(t *testing.T, open Open) {
	ctx := context.Background()
	s, c := openStore(t, open)
	key := []byte("-----BEGIN RSA PRIVATE KEY-----\nsecret\n-----END RSA PRIVATE KEY-----\n")
	if _, err := s.GetGitHubApp(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no App yet: err = %v, want ErrNotFound", err)
	}
	if _, _, err := s.GetGitHubAppKey(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no App key yet: err = %v, want ErrNotFound", err)
	}
	if err := s.DeleteGitHubApp(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("delete without an App: err = %v, want ErrNotFound", err)
	}
	if err := s.SaveGitHubApp(ctx, store.GitHubApp{AppID: 0}, key); err == nil {
		t.Error("App without an ID: no error")
	}
	if err := s.SaveGitHubApp(ctx, store.GitHubApp{AppID: 42}, nil); err == nil {
		t.Error("App without a key: no error")
	}
	b := createBot(t, s, "alpha")
	repos := []store.Repository{{ID: "r1", FullName: "acme/web", InstallationID: 7, Permission: "write", Branch: "main"}}
	if err := s.SetRepositories(ctx, b.ID, repos); err == nil {
		t.Error("repositories without an App: no error")
	}

	if err := s.SaveGitHubApp(ctx, store.GitHubApp{AppID: 42, Slug: "sibot-acme"}, key); err != nil {
		t.Fatal(err)
	}
	id, got, err := s.GetGitHubAppKey(ctx)
	if err != nil || id != 42 || !bytes.Equal(got, key) {
		t.Fatalf("GetGitHubAppKey = %d, %q, %v", id, got, err)
	}
	if app, _ := s.GetGitHubApp(ctx); app.Slug != "sibot-acme" || app.AppID != 42 || !app.CreatedAt.Equal(t0) || !app.KeyUpdatedAt.Equal(t0) {
		t.Errorf("GetGitHubApp = %+v", app)
	}

	if err := s.SetRepositories(ctx, b.ID, repos); err != nil {
		t.Fatal(err)
	}
	// The same App takes a new key at any time and keeps when it was
	// registered; another App, or none, waits until no bot has
	// repositories.
	c.advance(time.Hour)
	if err := s.SaveGitHubApp(ctx, store.GitHubApp{AppID: 42, Slug: "sibot-acme2"}, []byte("new key")); err != nil {
		t.Errorf("replace the key: %v", err)
	}
	if app, _ := s.GetGitHubApp(ctx); app.Slug != "sibot-acme2" || !app.CreatedAt.Equal(t0) || !app.KeyUpdatedAt.Equal(c.now()) {
		t.Errorf("after replacing the key: %+v", app)
	}
	if _, got, _ := s.GetGitHubAppKey(ctx); string(got) != "new key" {
		t.Errorf("key after replacing = %q", got)
	}
	if err := s.SaveGitHubApp(ctx, store.GitHubApp{AppID: 43, Slug: "other"}, key); !errors.Is(err, store.ErrInUse) {
		t.Errorf("replace an App in use: err = %v, want ErrInUse", err)
	}
	if err := s.DeleteGitHubApp(ctx); !errors.Is(err, store.ErrInUse) {
		t.Errorf("delete an App in use: err = %v, want ErrInUse", err)
	}
	// A deleted bot doesn't hold the App.
	if err := s.DeleteBot(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Hour)
	if err := s.SaveGitHubApp(ctx, store.GitHubApp{AppID: 43, Slug: "other"}, key); err != nil {
		t.Errorf("replace an unused App: %v", err)
	}
	if app, _ := s.GetGitHubApp(ctx); app.AppID != 43 || app.Slug != "other" || !app.CreatedAt.Equal(c.now()) {
		t.Errorf("after replacing: %+v", app)
	}
	if err := s.DeleteGitHubApp(ctx); err != nil {
		t.Errorf("delete an unused App: %v", err)
	}
	if _, _, err := s.GetGitHubAppKey(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("key after delete: %v", err)
	}
	if err := s.DeleteGitHubApp(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}

	if err := s.SaveGitHubApp(ctx, store.GitHubApp{AppID: 44, Slug: "x"}, key); err != nil {
		t.Fatal(err)
	}
	noKey := open(t, Options{})
	if _, _, err := noKey.GetGitHubAppKey(ctx); !errors.Is(err, store.ErrNoKey) {
		t.Errorf("key without the master key: err = %v, want ErrNoKey", err)
	}
	if err := noKey.SaveGitHubApp(ctx, store.GitHubApp{AppID: 44}, key); !errors.Is(err, store.ErrNoKey) {
		t.Errorf("save without the master key: err = %v, want ErrNoKey", err)
	}
	if app, err := noKey.GetGitHubApp(ctx); err != nil || app.AppID != 44 {
		t.Errorf("GetGitHubApp without the master key = %+v, %v", app, err)
	}
}

func testRepositories(t *testing.T, open Open) {
	ctx := context.Background()
	s, _ := openStore(t, open)
	if err := s.SaveGitHubApp(ctx, store.GitHubApp{AppID: 1, Slug: "s"}, []byte("k")); err != nil {
		t.Fatal(err)
	}
	a := createBot(t, s, "alpha")
	b := createBot(t, s, "beta")
	repos := []store.Repository{
		{ID: "r2", FullName: "acme/web", InstallationID: 7, Permission: "write", Commit: "abc", MountPath: "/w"},
		{ID: "r1", FullName: "acme/api", InstallationID: 7, Permission: "read", Branch: "dev"},
	}
	if got, err := s.ListRepositories(ctx, a.ID); err != nil || len(got) != 0 {
		t.Errorf("no repositories yet: %+v, %v", got, err)
	}
	if err := s.SetRepositories(ctx, a.ID, repos); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListRepositories(ctx, a.ID); !reflect.DeepEqual(got, []store.Repository{repos[1], repos[0]}) {
		t.Errorf("ListRepositories = %+v, want by full name", got)
	}
	if got, _ := s.ListRepositories(ctx, b.ID); len(got) != 0 {
		t.Errorf("beta's repositories: %+v", got)
	}
	for name, bad := range map[string][]store.Repository{
		"same ID":   {{ID: "r1", FullName: "acme/a"}, {ID: "r1", FullName: "acme/b"}},
		"same name": {{ID: "r1", FullName: "acme/a"}, {ID: "r2", FullName: "acme/a"}},
		"no ID":     {{FullName: "acme/a"}},
		"no name":   {{ID: "r1"}},
	} {
		if err := s.SetRepositories(ctx, a.ID, bad); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if got, _ := s.ListRepositories(ctx, a.ID); len(got) != 2 {
		t.Errorf("a failed SetRepositories changed the list: %+v", got)
	}
	// Two bots may bind the same repository.
	if err := s.SetRepositories(ctx, b.ID, repos[:1]); err != nil {
		t.Errorf("same repository on another bot: %v", err)
	}
	if err := s.SetRepositories(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListRepositories(ctx, a.ID); len(got) != 0 {
		t.Errorf("after clearing: %+v", got)
	}
	if err := s.SetRepositories(ctx, store.NewBotID(), nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SetRepositories on a missing bot: err = %v, want ErrNotFound", err)
	}
}
