package firestore

import (
	"bytes"
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/storetest"
)

// The tests run against the Firestore emulator and are skipped without it:
//
//	gcloud emulators firestore start --host-port=127.0.0.1:8681  (or see README.md)
//	FIRESTORE_EMULATOR_HOST=127.0.0.1:8681 go test ./internal/store/firestore/
//
// Each test gets a project of its own, so they never see each other's data.
func emulator(t *testing.T) {
	t.Helper()
	if os.Getenv("FIRESTORE_EMULATOR_HOST") == "" {
		t.Skip("FIRESTORE_EMULATOR_HOST is not set")
	}
}

func openOn(t *testing.T, project string, cfg Config) *Store {
	t.Helper()
	cfg.ProjectID = project
	s, err := Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func newProject() string { return "sibot-test-" + randomID()[:12] }

func TestConformance(t *testing.T) {
	emulator(t)
	storetest.Run(t, func(t *testing.T) storetest.Open {
		project := newProject()
		return func(t *testing.T, o storetest.Options) store.Store {
			return openOn(t, project, Config{Now: o.Now, Key: o.Key})
		}
	})
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// A holder that stops renewing (Close stands in for a crash) keeps the lease
// until it expires; then another takes it over.
func TestLeaseTakeoverAfterExpiry(t *testing.T) {
	emulator(t)
	ctx := context.Background()
	p := newProject()
	c := &clock{t: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	a, err := Open(ctx, Config{ProjectID: p, Now: c.now, LeaseTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.AcquireLease(ctx); err != nil {
		t.Fatal(err)
	}
	_ = a.Close()

	b := openOn(t, p, Config{Now: c.now, LeaseTTL: time.Hour})
	if _, err := b.AcquireLease(ctx); !errors.Is(err, store.ErrLocked) {
		t.Fatalf("before expiry: err = %v, want ErrLocked", err)
	}
	c.advance(time.Hour)
	l, err := b.AcquireLease(ctx)
	if err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	_ = l.Release(ctx)
}

// A holder whose lease was taken over finds out on its next renewal.
func TestLeaseLost(t *testing.T) {
	emulator(t)
	ctx := context.Background()
	p := newProject()
	a := openOn(t, p, Config{LeaseTTL: 300 * time.Millisecond})
	l, err := a.AcquireLease(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.leaseRef().Set(ctx, leaseDoc{Holder: "other", ExpireAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-l.Lost():
	case <-time.After(5 * time.Second):
		t.Fatal("lease not reported lost")
	}
	// Releasing a lost lease leaves the new holder's alone.
	if err := l.Release(ctx); err != nil {
		t.Fatal(err)
	}
	snap, err := a.leaseRef().Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var d leaseDoc
	_ = snap.DataTo(&d)
	if d.Holder != "other" {
		t.Errorf("holder after release = %q, want other", d.Holder)
	}
}

// The TTL policy deletes expired events late; until then MarkEventSeen
// treats them as gone.
func TestExpiredEventIsNew(t *testing.T) {
	emulator(t)
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	s := openOn(t, newProject(), Config{Now: c.now}).Bot(store.NewBotID())
	if first, err := s.MarkEventSeen(ctx, "Ev1"); err != nil || !first {
		t.Fatalf("first = %v, %v", first, err)
	}
	c.advance(store.EventRetention)
	if first, err := s.MarkEventSeen(ctx, "Ev1"); err != nil || !first {
		t.Errorf("after the retention, without a prune: first = %v, %v; want true", first, err)
	}
	if first, _ := s.MarkEventSeen(ctx, "Ev1"); first {
		t.Error("the renewed event isn't remembered")
	}
}

func TestSecretsSealed(t *testing.T) {
	emulator(t)
	ctx := context.Background()
	k, _ := secret.Parse(secret.Generate())
	s := openOn(t, newProject(), Config{Key: k})
	b, err := s.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: "alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSlack(ctx, b.ID, store.SlackApp{AppID: "A1"}, store.SlackTokens{BotToken: "xoxb-secret", AppToken: "xapp-secret"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveGitHubApp(ctx, store.GitHubApp{AppID: 7}, []byte("-----BEGIN RSA PRIVATE KEY-----\nsecret")); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{colSlack + "/" + b.ID, colConfig + "/githubApp"} {
		snap, err := s.c.Doc(ref).Get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for field, v := range snap.Data() {
			if raw, ok := v.([]byte); ok && (bytes.Contains(raw, []byte("secret")) || bytes.Contains(raw, []byte("xoxb"))) {
				t.Errorf("%s.%s is stored in the clear", ref, field)
			}
		}
	}
	// Swapping the two sealed tokens doesn't hand one out as the other.
	snap, _ := s.slackRef(b.ID).Get(ctx)
	var d slackDoc
	_ = snap.DataTo(&d)
	d.BotToken, d.AppToken = d.AppToken, d.BotToken
	if _, err := s.slackRef(b.ID).Set(ctx, d); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSlackTokens(ctx, b.ID); !errors.Is(err, secret.ErrCorrupt) {
		t.Errorf("swapped tokens: err = %v, want secret.ErrCorrupt", err)
	}
}
