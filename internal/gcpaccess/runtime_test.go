package gcpaccess

import (
	"context"
	"log/slog"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	agentfake "github.com/noi/sibot/internal/client/agent/fake"
	"github.com/noi/sibot/internal/client/gcp"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/sqlite"
)

type fakeMinter struct {
	mu    sync.Mutex
	calls []mintCall
	fail  map[string]error // by service account
	n     int
}

type mintCall struct {
	Email    string
	Scopes   []string
	Lifetime time.Duration
}

func (m *fakeMinter) GenerateAccessToken(_ context.Context, email string, scopes []string, lifetime time.Duration) (gcp.Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, mintCall{email, scopes, lifetime})
	if err := m.fail[email]; err != nil {
		return gcp.Token{}, err
	}
	m.n++
	return gcp.Token{Value: "ya29.token-" + string(rune('0'+m.n)), Expiry: time.Now().Add(lifetime)}, nil
}

type fixture struct {
	st    store.Store
	api   *agentfake.Client
	mint  *fakeMinter
	rt    *Runtime
	botID string
	vault string
	cred  string
}

// newFixture saves a bot with set and, when a service is on, a vault and
// credential, as manage would.
func newFixture(t *testing.T, set store.GCPSettings) *fixture {
	t.Helper()
	ctx := context.Background()
	st, err := sqlite.Open(ctx, sqlite.Config{Path: sqlite.Memory})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	b, err := st.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: "alpha"})
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{st: st, api: agentfake.New(), mint: &fakeMinter{fail: map[string]error{}}, botID: b.ID}
	if set.AnyEnabled() {
		v, _ := f.api.CreateVault(ctx, agent.VaultDef{Name: "v"})
		cr, _ := f.api.CreateEnvCredential(ctx, v.ID, agent.EnvCredentialDef{EnvVar: EnvVar, Secret: UnsetToken, AllowedHosts: Hosts(Enabled(set))})
		f.vault, f.cred = v.ID, cr.ID
		if err := st.SaveGCPResources(ctx, b.ID, v.ID, cr.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SaveGCPSettings(ctx, b.ID, set, false); err != nil {
		t.Fatal(err)
	}
	f.rt = NewRuntime(st, f.api, f.mint, slog.New(slog.DiscardHandler))
	return f
}

func (f *fixture) secret() string {
	return f.api.Vaults()[f.vault].Credentials[f.cred].Secret
}

func TestBeforeTurn(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, settings(true, true))
	b := f.rt.ForBot(f.botID)

	b.BeforeTurn(ctx)
	if got := f.secret(); got != "ya29.token-1" {
		t.Errorf("secret = %q", got)
	}
	want := mintCall{Email: sa, Lifetime: time.Hour, Scopes: []string{
		"https://www.googleapis.com/auth/logging.read", "https://www.googleapis.com/auth/bigquery",
	}}
	if len(f.mint.calls) != 1 || !reflect.DeepEqual(f.mint.calls[0], want) {
		t.Errorf("minted %+v", f.mint.calls)
	}
	b.BeforeTurn(ctx)
	if got := f.secret(); got != "ya29.token-2" {
		t.Errorf("each turn gets a fresh token: %q", got)
	}

	// A failed mint is saved for the admin UI, and cleared by the next
	// success. The credential keeps the old token.
	f.mint.fail[sa] = &gcp.APIError{Status: 403, Message: "getAccessToken denied"}
	b.BeforeTurn(ctx)
	chk, _ := f.st.GetGCPCheck(ctx, f.botID)
	if chk.TurnError == "" || chk.TurnErrorAt.IsZero() || f.secret() != "ya29.token-2" {
		t.Errorf("after a failure: %+v, secret %q", chk, f.secret())
	}
	delete(f.mint.fail, sa)
	b.BeforeTurn(ctx)
	if chk, _ := f.st.GetGCPCheck(ctx, f.botID); chk.TurnError != "" {
		t.Errorf("not cleared: %+v", chk)
	}
}

func TestBeforeTurnWithEverythingOff(t *testing.T) {
	f := newFixture(t, settings(false, false))
	f.rt.ForBot(f.botID).BeforeTurn(context.Background())
	if len(f.mint.calls) != 0 {
		t.Errorf("minted with every service off: %+v", f.mint.calls)
	}
}

func TestBeforeTurnCredentialGone(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, settings(true, false))
	if err := f.api.DeleteCredential(ctx, f.vault, f.cred); err != nil {
		t.Fatal(err)
	}
	f.rt.ForBot(f.botID).BeforeTurn(ctx)
	if chk, _ := f.st.GetGCPCheck(ctx, f.botID); chk.TurnError == "" {
		t.Errorf("a missing credential isn't reported: %+v", chk)
	}
}

func TestRevokedSince(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, settings(true, false))
	b := f.rt.ForBot(f.botID)
	before := time.Now().Add(-time.Second)
	if b.RevokedSince(ctx, before) {
		t.Error("revoked before anything was turned off")
	}
	if err := f.st.SaveGCPSettings(ctx, f.botID, settings(false, false), true); err != nil {
		t.Fatal(err)
	}
	if !b.RevokedSince(ctx, before) {
		t.Error("not revoked after turning logging off")
	}
	if b.RevokedSince(ctx, time.Now().Add(time.Second)) {
		t.Error("revoked for a turn that started later")
	}
}
