package storetest

import (
	"context"
	"testing"
	"time"

	"github.com/noi/sibot/internal/store"
)

func testBotStatus(t *testing.T, open Open) {
	ctx := context.Background()
	s, c := openStore(t, open)
	if got, err := s.ListBotStatus(ctx); err != nil || len(got) != 0 {
		t.Errorf("no status yet: %+v, %v", got, err)
	}
	a, b := store.NewBotID(), store.NewBotID()
	if err := s.SaveBotStatus(ctx, a, store.BotStatus{State: store.Starting, Since: t0}); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Second)
	if err := s.SaveBotStatus(ctx, a, store.BotStatus{State: store.Failed, Message: "invalid_auth", Since: c.now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBotStatus(ctx, b, store.BotStatus{State: store.Running, Since: t0}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListBotStatus(ctx)
	if err != nil || len(got) != 2 {
		t.Fatalf("ListBotStatus = %+v, %v", got, err)
	}
	if st := got[a]; st.State != store.Failed || st.Message != "invalid_auth" || !st.Since.Equal(c.now()) || !st.ReportedAt.Equal(c.now()) {
		t.Errorf("a = %+v", st)
	}
	if st := got[b]; st.State != store.Running || st.Message != "" || !st.Since.Equal(t0) {
		t.Errorf("b = %+v", st)
	}
}

// testWatchChanges checks that a write through one Store reaches a watcher
// on another, as one process's write reaches another's.
func testWatchChanges(t *testing.T, open Open) {
	ctx, cancel := context.WithCancel(context.Background())
	k := newKey(t)
	w := open(t, Options{Key: k})
	s := open(t, Options{Key: k})
	ch := w.WatchChanges(ctx)

	settle := func() {
		for {
			select {
			case <-ch:
			case <-time.After(1500 * time.Millisecond):
				return
			}
		}
	}
	expect := func(what string, write func() error) {
		t.Helper()
		settle()
		if err := write(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Errorf("no change notified after %s", what)
		}
	}
	b := createBot(t, s, "alpha")
	expect("UpdateBot", func() error { return s.UpdateBot(ctx, store.Bot{ID: b.ID, Name: "alpha", Enabled: true}) })
	expect("SetChannels", func() error { return s.SetChannels(ctx, b.ID, store.ScopeAll, nil) })
	expect("SaveSlack", func() error {
		return s.SaveSlack(ctx, b.ID, store.SlackApp{AppID: "A1"}, store.SlackTokens{BotToken: "xoxb-1", AppToken: "xapp-1"})
	})
	expect("SaveGCPSettings", func() error {
		return s.SaveGCPSettings(ctx, b.ID, store.GCPSettings{ServiceAccount: "a@p-123456.iam.gserviceaccount.com"}, false)
	})
	expect("RequestGCPCheck", func() error { return s.RequestGCPCheck(ctx, b.ID) })
	expect("SaveSettings", func() error {
		return s.SaveSettings(ctx, store.Settings{ThreadIdleArchive: time.Hour, DefaultModel: "m"})
	})

	cancel()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("channel not closed after ctx is done")
		}
	}
}
