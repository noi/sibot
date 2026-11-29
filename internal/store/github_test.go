package store

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestGitHubApps(t *testing.T) {
	ctx := context.Background()
	s, path := openWithKey(t)
	key := []byte("-----BEGIN RSA PRIVATE KEY-----\nsecret\n-----END RSA PRIVATE KEY-----\n")
	if err := s.SaveGitHubApp(ctx, GitHubApp{AppID: 42, Slug: "sibot-acme"}, key); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetGitHubAppKey(ctx, 42)
	if err != nil || !bytes.Equal(got, key) {
		t.Fatalf("GetGitHubAppKey = %q, %v", got, err)
	}
	apps, _ := s.ListGitHubApps(ctx)
	if len(apps) != 1 || apps[0].Slug != "sibot-acme" {
		t.Errorf("ListGitHubApps = %+v", apps)
	}

	b, _ := s.CreateBot(ctx, Bot{ID: NewBotID(), Name: "alpha"})
	repos := []Repository{{ID: "r1", FullName: "acme/web", InstallationID: 7, Permission: "write", Branch: "main"}}
	if err := s.SetRepositories(ctx, b.ID, 42, repos); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListRepositories(ctx, b.ID); !reflect.DeepEqual(got, repos) {
		t.Errorf("ListRepositories = %+v", got)
	}
	if bot, _ := s.GetBot(ctx, b.ID); bot.GitHubAppID != 42 {
		t.Errorf("GitHubAppID = %d", bot.GitHubAppID)
	}
	if err := s.SetRepositories(ctx, b.ID, 99, nil); err == nil {
		t.Error("an App that isn't registered: no error")
	}
	if err := s.SetRepositories(ctx, b.ID, 0, repos); err == nil {
		t.Error("repositories without an App: no error")
	}
	if err := s.DeleteGitHubApp(ctx, 42); !errors.Is(err, ErrInUse) {
		t.Errorf("delete an App in use: err = %v, want ErrInUse", err)
	}
	// A deleted bot doesn't hold the App.
	if err := s.DeleteBot(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteGitHubApp(ctx, 42); err != nil {
		t.Errorf("delete an unused App: %v", err)
	}
	if _, err := s.GetGitHubAppKey(ctx, 42); !errors.Is(err, ErrNotFound) {
		t.Errorf("key after delete: %v", err)
	}

	// The key isn't in the file in the clear.
	if err := s.SaveGitHubApp(ctx, GitHubApp{AppID: 43, Slug: "x"}, key); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	raw := openRaw(t, path)
	var sealed []byte
	if err := raw.QueryRow(`SELECT private_key FROM github_apps WHERE app_id = 43`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("secret")) {
		t.Error("private key stored in the clear")
	}
}
