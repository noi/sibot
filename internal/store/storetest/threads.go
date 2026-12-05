package storetest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/agent"
	"github.com/noi/sibot/internal/store"
)

func testThreadLifecycle(t *testing.T, open Open) {
	ctx := context.Background()
	st, c := openStore(t, open)
	s := st.Bot(store.NewBotID())
	k := key("100.000001")

	if _, err := s.GetThread(ctx, k); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetThread before create: err = %v, want ErrNotFound", err)
	}
	if err := s.TouchThread(ctx, k); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("TouchThread before create: err = %v, want ErrNotFound", err)
	}
	if err := s.FinishTurn(ctx, k); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("FinishTurn before create: err = %v, want ErrNotFound", err)
	}
	if err := s.MarkThreadArchived(ctx, k); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("MarkThreadArchived before create: err = %v, want ErrNotFound", err)
	}
	if err := s.MarkThreadSeen(ctx, k, "100.000002"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("MarkThreadSeen before create: err = %v, want ErrNotFound", err)
	}

	created, err := s.CreateThread(ctx, k, "sess_1", "U1")
	if err != nil {
		t.Fatal(err)
	}
	want := store.Thread{Key: k, SessionID: "sess_1", StartedBy: "U1", CreatedAt: t0, LastActiveAt: t0}
	if !threadEqual(created, want) {
		t.Errorf("CreateThread = %+v, want %+v", created, want)
	}
	got, err := s.GetThread(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	if !threadEqual(got, want) {
		t.Errorf("GetThread = %+v, want %+v", got, want)
	}

	c.advance(time.Hour)
	if err := s.TouchThread(ctx, k); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetThread(ctx, k); !got.LastActiveAt.Equal(t0.Add(time.Hour)) || !got.CreatedAt.Equal(t0) {
		t.Errorf("after touch: created %v, last active %v; want %v, %v", got.CreatedAt, got.LastActiveAt, t0, t0.Add(time.Hour))
	}
	if err := s.MarkThreadSeen(ctx, k, "100.000002"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetThread(ctx, k); got.SeenTS != "100.000002" {
		t.Errorf("SeenTS = %q, want 100.000002", got.SeenTS)
	}
	c.advance(time.Minute)
	if err := s.FinishTurn(ctx, k); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetThread(ctx, k); got.Turns != 1 || !got.LastActiveAt.Equal(c.now()) {
		t.Errorf("after a turn: %+v", got)
	}

	if _, err := s.CreateThread(ctx, k, "sess_2", "U2"); !errors.Is(err, store.ErrThreadActive) {
		t.Fatalf("CreateThread on active thread: err = %v, want ErrThreadActive", err)
	}
	if got, _ := s.GetThread(ctx, k); got.SessionID != "sess_1" || got.StartedBy != "U1" || got.Turns != 1 {
		t.Errorf("after refused create: %+v", got)
	}

	c.advance(time.Hour)
	archivedAt := c.now()
	if err := s.MarkThreadArchived(ctx, k); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Hour)
	if err := s.MarkThreadArchived(ctx, k); err != nil {
		t.Fatalf("MarkThreadArchived twice: %v", err)
	}
	got, _ = s.GetThread(ctx, k)
	if !got.Archived() || !got.ArchivedAt.Equal(archivedAt) {
		t.Errorf("ArchivedAt = %v, want %v (the first mark)", got.ArchivedAt, archivedAt)
	}

	renewed, err := s.CreateThread(ctx, k, "sess_2", "U2")
	if err != nil {
		t.Fatalf("CreateThread on archived thread: %v", err)
	}
	want = store.Thread{Key: k, SessionID: "sess_2", StartedBy: "U2", CreatedAt: c.now(), LastActiveAt: c.now()}
	got, _ = s.GetThread(ctx, k)
	if !threadEqual(renewed, want) || !threadEqual(got, want) {
		t.Errorf("after re-create: returned %+v, stored %+v, want %+v", renewed, got, want)
	}
}

func testThreadKeyIncludesTeam(t *testing.T, open Open) {
	ctx := context.Background()
	st, _ := openStore(t, open)
	s := st.Bot(store.NewBotID())
	a := store.ThreadKey{TeamID: "T1", ChannelID: "C1", RootTS: "1.1"}
	b := store.ThreadKey{TeamID: "T2", ChannelID: "C1", RootTS: "1.1"}
	c := store.ThreadKey{TeamID: "T1", ChannelID: "C2", RootTS: "1.1"}
	for i, k := range []store.ThreadKey{a, b, c} {
		if _, err := s.CreateThread(ctx, k, agent.SessionID(fmt.Sprint("sess_", i)), "U1"); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := s.GetThread(ctx, b); got.SessionID != "sess_1" {
		t.Errorf("GetThread(%v).SessionID = %q, want sess_1", b, got.SessionID)
	}
	if got, _ := s.GetThread(ctx, c); got.SessionID != "sess_2" {
		t.Errorf("GetThread(%v).SessionID = %q, want sess_2", c, got.SessionID)
	}
}

func testCreateThreadConcurrent(t *testing.T, open Open) {
	ctx := context.Background()
	st, _ := openStore(t, open)
	s := st.Bot(store.NewBotID())
	const n = 20
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		winners []agent.SessionID
	)
	for i := range n {
		wg.Go(func() {
			id := agent.SessionID(fmt.Sprintf("sess_%d", i))
			_, err := s.CreateThread(ctx, key("1.1"), id, "U1")
			switch {
			case err == nil:
				mu.Lock()
				winners = append(winners, id)
				mu.Unlock()
			case !errors.Is(err, store.ErrThreadActive):
				t.Errorf("CreateThread: %v", err)
			}
		})
	}
	wg.Wait()
	if len(winners) != 1 {
		t.Fatalf("%d CreateThread calls succeeded (%v), want 1", len(winners), winners)
	}
	if got, _ := s.GetThread(ctx, key("1.1")); got.SessionID != winners[0] {
		t.Errorf("stored session %q, want the winner %q", got.SessionID, winners[0])
	}
}

func testFinishTurnConcurrent(t *testing.T, open Open) {
	ctx := context.Background()
	st, _ := openStore(t, open)
	s := st.Bot(store.NewBotID())
	if _, err := s.CreateThread(ctx, key("1.1"), "sess_1", "U1"); err != nil {
		t.Fatal(err)
	}
	const n = 10
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			if err := s.FinishTurn(ctx, key("1.1")); err != nil {
				t.Errorf("FinishTurn: %v", err)
			}
		})
	}
	wg.Wait()
	if got, _ := s.GetThread(ctx, key("1.1")); got.Turns != n {
		t.Errorf("Turns = %d, want %d", got.Turns, n)
	}
}

func testListIdleThreads(t *testing.T, open Open) {
	ctx := context.Background()
	st, c := openStore(t, open)
	s := st.Bot(store.NewBotID())
	const idle = 72 * time.Hour

	// Created 100h, 80h, 75h, 72h and 10h before the check.
	for _, root := range []string{"old", "archived", "mid", "exact", "fresh"} {
		if _, err := s.CreateThread(ctx, key(root), agent.SessionID("sess_"+root), "U1"); err != nil {
			t.Fatal(err)
		}
		switch root {
		case "old":
			c.advance(20 * time.Hour)
		case "archived":
			if err := s.MarkThreadArchived(ctx, key(root)); err != nil {
				t.Fatal(err)
			}
			c.advance(5 * time.Hour)
		case "mid":
			c.advance(3 * time.Hour)
		case "exact":
			c.advance(62 * time.Hour)
		}
	}
	c.advance(10 * time.Hour)

	got, err := s.ListIdleThreads(ctx, idle)
	if err != nil {
		t.Fatal(err)
	}
	var roots []string
	for _, th := range got {
		roots = append(roots, th.Key.RootTS)
	}
	if want := "old,mid,exact"; strings.Join(roots, ",") != want {
		t.Errorf("idle threads = %v, want %s", roots, want)
	}

	// Activity takes a thread off the list.
	if err := s.TouchThread(ctx, key("old")); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ListIdleThreads(ctx, idle)
	if len(got) != 2 || got[0].Key.RootTS != "mid" {
		t.Errorf("after touching old: %+v", got)
	}

	none, err := s.ListIdleThreads(ctx, 1000*time.Hour)
	if err != nil || len(none) != 0 {
		t.Errorf("ListIdleThreads(1000h) = %v, %v; want none", none, err)
	}

	active, err := s.ListActiveThreads(ctx)
	if err != nil {
		t.Fatal(err)
	}
	roots = roots[:0]
	for _, th := range active {
		roots = append(roots, th.Key.RootTS)
	}
	if want := "mid,exact,fresh,old"; strings.Join(roots, ",") != want {
		t.Errorf("active threads = %v, want %s", roots, want)
	}
}

func testThreadsPerBot(t *testing.T, open Open) {
	ctx := context.Background()
	s, c := openStore(t, open)
	a, b := s.Bot(store.NewBotID()), s.Bot(store.NewBotID())
	k := key("1.1")

	if _, err := a.CreateThread(ctx, k, "sess_a", "U1"); err != nil {
		t.Fatal(err)
	}
	// Both bots mentioned in one thread: each has its own session.
	if _, err := b.CreateThread(ctx, k, "sess_b", "U1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.GetThread(ctx, k); got.SessionID != "sess_b" {
		t.Errorf("bot b's session = %q", got.SessionID)
	}
	c.advance(2 * time.Hour)
	if idle, _ := a.ListIdleThreads(ctx, time.Hour); len(idle) != 1 || idle[0].SessionID != "sess_a" {
		t.Errorf("bot a's idle threads = %+v", idle)
	}
	if err := a.MarkThreadArchived(ctx, k); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.GetThread(ctx, k); got.Archived() {
		t.Error("archiving bot a's thread archived bot b's")
	}
	if active, _ := b.ListActiveThreads(ctx); len(active) != 1 || active[0].SessionID != "sess_b" {
		t.Errorf("bot b's active threads = %+v", active)
	}

	if first, _ := a.MarkEventSeen(ctx, "Ev1"); !first {
		t.Error("bot a: Ev1 not first")
	}
	if first, _ := b.MarkEventSeen(ctx, "Ev1"); !first {
		t.Error("bot b: Ev1 seen by bot a counted as seen")
	}
}

func testListAndFindThreads(t *testing.T, open Open) {
	ctx := context.Background()
	s, c := openStore(t, open)
	a, b := store.NewBotID(), store.NewBotID()
	if _, err := s.Bot(a).CreateThread(ctx, key("1.1"), "sess_a", "U1"); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	if _, err := s.Bot(b).CreateThread(ctx, key("1.1"), "sess_b", "U2"); err != nil {
		t.Fatal(err)
	}
	if err := s.Bot(a).FinishTurn(ctx, key("1.1")); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	if err := s.Bot(a).FinishTurn(ctx, key("1.1")); err != nil {
		t.Fatal(err)
	}

	all, err := s.ListThreads(ctx, "", 10)
	if err != nil || len(all) != 2 || all[0].BotID != a || all[0].Turns != 2 || all[1].StartedBy != "U2" {
		t.Errorf("ListThreads = %+v, %v; want bot a's (newest activity) first", all, err)
	}
	if one, _ := s.ListThreads(ctx, b, 10); len(one) != 1 || one[0].SessionID != "sess_b" || one[0].BotID != b {
		t.Errorf("ListThreads(b) = %+v", one)
	}
	if lim, _ := s.ListThreads(ctx, "", 1); len(lim) != 1 || lim[0].BotID != a {
		t.Errorf("limit 1: %+v", lim)
	}
	if none, err := s.ListThreads(ctx, store.NewBotID(), 10); err != nil || len(none) != 0 {
		t.Errorf("ListThreads of a bot without threads = %+v, %v", none, err)
	}
	got, err := s.FindThread(ctx, "sess_b")
	if err != nil || got.BotID != b || got.Key != key("1.1") || got.StartedBy != "U2" {
		t.Errorf("FindThread = %+v, %v", got, err)
	}
	if _, err := s.FindThread(ctx, "sess_x"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("FindThread(missing): %v", err)
	}
	// A new session in the thread starts counting again, and the old one
	// is no longer found.
	_ = s.Bot(a).MarkThreadArchived(ctx, key("1.1"))
	if th, _ := s.Bot(a).CreateThread(ctx, key("1.1"), "sess_a2", "U3"); th.Turns != 0 || th.StartedBy != "U3" {
		t.Errorf("renewed thread = %+v", th)
	}
	if got, _ := s.FindThread(ctx, "sess_a2"); got.BotID != a {
		t.Errorf("FindThread(sess_a2) = %+v", got)
	}
	if _, err := s.FindThread(ctx, "sess_a"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("FindThread(replaced session): err = %v, want ErrNotFound", err)
	}
}
