package store

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestGitHubApp(t *testing.T) {
	ctx := context.Background()
	s, path := openWithKey(t)
	key := []byte("-----BEGIN RSA PRIVATE KEY-----\nsecret\n-----END RSA PRIVATE KEY-----\n")
	if _, err := s.GetGitHubApp(ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("no App yet: err = %v, want ErrNotFound", err)
	}
	b, _ := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "alpha"})
	repos := []Repository{{ID: "r1", FullName: "acme/web", InstallationID: 7, Permission: "write", Branch: "main"}}
	if err := s.SetRepositories(ctx, b.ID, repos); err == nil {
		t.Error("repositories without an App: no error")
	}

	if err := s.SaveGitHubApp(ctx, GitHubApp{AppID: 42, Slug: "sibot-acme"}, key); err != nil {
		t.Fatal(err)
	}
	id, got, err := s.GetGitHubAppKey(ctx)
	if err != nil || id != 42 || !bytes.Equal(got, key) {
		t.Fatalf("GetGitHubAppKey = %d, %q, %v", id, got, err)
	}
	if app, _ := s.GetGitHubApp(ctx); app.Slug != "sibot-acme" {
		t.Errorf("GetGitHubApp = %+v", app)
	}

	if err := s.SetRepositories(ctx, b.ID, repos); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListRepositories(ctx, b.ID); !reflect.DeepEqual(got, repos) {
		t.Errorf("ListRepositories = %+v", got)
	}
	// The same App takes a new key at any time; another App, or none, waits
	// until no bot has repositories.
	if err := s.SaveGitHubApp(ctx, GitHubApp{AppID: 42, Slug: "sibot-acme"}, []byte("new key")); err != nil {
		t.Errorf("replace the key: %v", err)
	}
	if err := s.SaveGitHubApp(ctx, GitHubApp{AppID: 43, Slug: "other"}, key); !errors.Is(err, ErrInUse) {
		t.Errorf("replace an App in use: err = %v, want ErrInUse", err)
	}
	if err := s.DeleteGitHubApp(ctx); !errors.Is(err, ErrInUse) {
		t.Errorf("delete an App in use: err = %v, want ErrInUse", err)
	}
	// A deleted bot doesn't hold the App.
	if err := s.DeleteBot(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveGitHubApp(ctx, GitHubApp{AppID: 43, Slug: "other"}, key); err != nil {
		t.Errorf("replace an unused App: %v", err)
	}
	if app, _ := s.GetGitHubApp(ctx); app.AppID != 43 || app.Slug != "other" {
		t.Errorf("after replacing: %+v", app)
	}
	if err := s.DeleteGitHubApp(ctx); err != nil {
		t.Errorf("delete an unused App: %v", err)
	}
	if _, _, err := s.GetGitHubAppKey(ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("key after delete: %v", err)
	}
	if err := s.DeleteGitHubApp(ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}

	// The key isn't in the file in the clear.
	if err := s.SaveGitHubApp(ctx, GitHubApp{AppID: 44, Slug: "x"}, key); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	raw := openRaw(t, path)
	var sealed []byte
	if err := raw.QueryRow(`SELECT private_key FROM github_app`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("secret")) {
		t.Error("private key stored in the clear")
	}
}
