package repos

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"github.com/noi/sibot/internal/client/agent"
	agentfake "github.com/noi/sibot/internal/client/agent/fake"
	"github.com/noi/sibot/internal/client/repo"
	repofake "github.com/noi/sibot/internal/client/repo/fake"
	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/sqlite"
)

var key = []byte("app-key")

type harness struct {
	st  store.Store
	gh  *repofake.Client
	ag  *agentfake.Client
	svc *Service
	bot string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	k, _ := secret.Parse(secret.Generate())
	st, err := sqlite.Open(context.Background(), sqlite.Config{Path: sqlite.Memory, Key: k})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	gh := repofake.New()
	gh.AddApp(42, "sibot-acme", key,
		repo.Installation{ID: 7, Account: "acme", AccountType: "Organization", Contents: repo.Write, Repositories: []string{"acme/web", "acme/api"}},
		repo.Installation{ID: 8, Account: "acme-docs", AccountType: "Organization", Contents: repo.Read, Repositories: []string{"acme-docs/handbook"}},
	)
	ag := agentfake.New()
	b, err := st.CreateBot(context.Background(), store.Bot{ID: store.NewBotID(), Name: "alpha"})
	if err != nil {
		t.Fatal(err)
	}
	return &harness{st: st, gh: gh, ag: ag, svc: New(st, gh, ag, slog.New(slog.DiscardHandler)), bot: b.ID}
}

func TestSaveApp(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	if _, err := h.svc.SaveApp(ctx, 42, []byte("wrong")); !errors.Is(err, ErrInvalid) {
		t.Errorf("wrong key: err = %v, want ErrInvalid", err)
	}
	if _, err := h.svc.SaveApp(ctx, 41, key); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown App: err = %v, want ErrInvalid", err)
	}
	app, err := h.svc.SaveApp(ctx, 42, key)
	if err != nil || app.Slug != "sibot-acme" || len(app.Installations) != 2 || app.Error != "" {
		t.Fatalf("AddApp = %+v, %v", app, err)
	}
	if got, err := h.svc.App(ctx); err != nil || got.AppID != 42 || len(got.Installations) != 2 {
		t.Errorf("App = %+v, %v", got, err)
	}
}

func TestSetRepositoriesChecks(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	web := store.Repository{ID: "r1", FullName: "acme/web", InstallationID: 7, Permission: "write"}
	if err := h.svc.SetRepositories(ctx, h.bot, []store.Repository{web}); !errors.Is(err, ErrInvalid) {
		t.Errorf("no App registered: err = %v, want ErrInvalid", err)
	}
	if _, err := h.svc.SaveApp(ctx, 42, key); err != nil {
		t.Fatal(err)
	}
	for name, rs := range map[string][]store.Repository{
		"not installed":   {{ID: "r", FullName: "acme/secret", InstallationID: 7, Permission: "read"}},
		"wrong install":   {{ID: "r", FullName: "acme/web", InstallationID: 8, Permission: "read"}},
		"write not given": {{ID: "r", FullName: "acme-docs/handbook", InstallationID: 8, Permission: "write"}},
		"bad permission":  {{ID: "r", FullName: "acme/web", InstallationID: 7, Permission: "admin"}},
		"relative mount":  {{ID: "r", FullName: "acme/web", InstallationID: 7, Permission: "read", MountPath: "web"}},
		"bad commit":      {{ID: "r", FullName: "acme/web", InstallationID: 7, Permission: "read", Commit: "main"}},
		"same mount":      {web, {ID: "r2", FullName: "acme/api", InstallationID: 7, Permission: "read", MountPath: "/workspace/web"}},
	} {
		if err := h.svc.SetRepositories(ctx, h.bot, rs); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if err := h.svc.SetRepositories(ctx, h.bot, []store.Repository{web}); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.RemoveApp(ctx); !errors.Is(err, store.ErrInUse) {
		t.Errorf("remove the App while a bot has repositories: err = %v, want store.ErrInUse", err)
	}
	if err := h.svc.SetRepositories(ctx, h.bot, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.RemoveApp(ctx); err != nil {
		t.Errorf("remove the App: %v", err)
	}
}

// Each repository gets its own token, limited to it and to the bot's
// permission there, and a session's tokens are renewed only for the
// repositories the bot still has.
func TestTokens(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	if _, err := h.svc.SaveApp(ctx, 42, key); err != nil {
		t.Fatal(err)
	}
	rs := []store.Repository{
		{ID: "r1", FullName: "acme/web", InstallationID: 7, Permission: "write", Branch: "main"},
		{ID: "r2", FullName: "acme-docs/handbook", InstallationID: 8, Permission: "read", MountPath: "/docs"},
	}
	if err := h.svc.SetRepositories(ctx, h.bot, rs); err != nil {
		t.Fatal(err)
	}
	br := h.svc.ForBot(h.bot)
	res, err := br.SessionResources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].URL != "https://github.com/acme-docs/handbook" || res[0].MountPath != "/docs" ||
		res[1].URL != "https://github.com/acme/web" || res[1].Branch != "main" {
		t.Fatalf("resources = %+v", res)
	}
	mints := h.gh.Mints()
	want := []repofake.Minted{
		{AppID: 42, InstallationID: 8, Repos: []string{"acme-docs/handbook"}, Perm: repo.Read, Token: res[0].Token},
		{AppID: 42, InstallationID: 7, Repos: []string{"acme/web"}, Perm: repo.Write, Token: res[1].Token},
	}
	if !reflect.DeepEqual(mints, want) {
		t.Errorf("mints = %+v\nwant %+v", mints, want)
	}

	sess, _ := h.ag.CreateSession(ctx, agent.CreateSessionInput{Repositories: res})
	before := h.ag.RepoTokens(sess.ID)

	// The handbook is dropped from the bot: only web gets a new token.
	if err := h.svc.SetRepositories(ctx, h.bot, rs[:1]); err != nil {
		t.Fatal(err)
	}
	if err := br.Refresh(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	after := h.ag.RepoTokens(sess.ID)
	if after["https://github.com/acme/web"] == before["https://github.com/acme/web"] {
		t.Error("web's token not renewed")
	}
	if after["https://github.com/acme-docs/handbook"] != before["https://github.com/acme-docs/handbook"] {
		t.Error("a repository the bot no longer has got a new token")
	}
}

func TestNoRepositories(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	res, err := h.svc.ForBot(h.bot).SessionResources(ctx)
	if err != nil || len(res) != 0 {
		t.Errorf("SessionResources = %+v, %v", res, err)
	}
	// No repositories, so no call to the API at all.
	if err := h.svc.ForBot(h.bot).Refresh(ctx, "sess_missing"); err != nil {
		t.Errorf("Refresh without repositories: %v", err)
	}
}
