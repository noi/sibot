package storetest

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/store"
)

func testMarkEventSeen(t *testing.T, open Open) {
	ctx := context.Background()
	st, c := openStore(t, open)
	s := st.Bot(store.NewBotID())

	for i, want := range []bool{true, false, false} {
		got, err := s.MarkEventSeen(ctx, "Ev1")
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("call %d: MarkEventSeen(Ev1) = %v, want %v", i+1, got, want)
		}
	}
	if first, _ := s.MarkEventSeen(ctx, "Ev2"); !first {
		t.Error("MarkEventSeen(Ev2) = false, want true")
	}
	if _, err := s.MarkEventSeen(ctx, ""); err == nil {
		t.Error("MarkEventSeen(\"\"): no error")
	}
	// Remembered for the whole retention, pruned or not.
	c.advance(store.EventRetention - time.Millisecond)
	if _, err := s.PruneEvents(ctx); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.MarkEventSeen(ctx, "Ev1"); again {
		t.Error("Ev1 forgotten within the retention")
	}
}

func testMarkEventSeenConcurrent(t *testing.T, open Open) {
	ctx := context.Background()
	st, _ := openStore(t, open)
	s := st.Bot(store.NewBotID())
	const ids, callers = 10, 16

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first = map[string]int{}
	)
	for i := range ids * callers {
		id := fmt.Sprintf("Ev%d", i%ids)
		wg.Go(func() {
			ok, err := s.MarkEventSeen(ctx, id)
			if err != nil {
				t.Errorf("MarkEventSeen(%s): %v", id, err)
				return
			}
			if ok {
				mu.Lock()
				first[id]++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	for i := range ids {
		id := fmt.Sprintf("Ev%d", i)
		if first[id] != 1 {
			t.Errorf("%s reported as first %d times, want 1", id, first[id])
		}
	}
}

// Two Stores on one backend stand in for two processes sharing it.
func testMarkEventSeenAcrossStores(t *testing.T, open Open) {
	ctx := context.Background()
	botID := store.NewBotID()
	a := open(t, Options{}).Bot(botID)
	b := open(t, Options{}).Bot(botID)

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		count int
	)
	for i := range 40 {
		st := a
		if i%2 == 1 {
			st = b
		}
		wg.Go(func() {
			ok, err := st.MarkEventSeen(ctx, "Ev1")
			if err != nil {
				t.Errorf("MarkEventSeen: %v", err)
				return
			}
			if ok {
				mu.Lock()
				count++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if count != 1 {
		t.Errorf("first reported %d times across two stores, want 1", count)
	}
}

func testPruneEvents(t *testing.T, open Open) {
	ctx := context.Background()
	st, c := openStore(t, open)
	s := st.Bot(store.NewBotID())
	other := st.Bot(store.NewBotID())

	if _, err := s.MarkEventSeen(ctx, "old"); err != nil {
		t.Fatal(err)
	}
	if _, err := other.MarkEventSeen(ctx, "other-old"); err != nil {
		t.Fatal(err)
	}
	c.advance(store.EventRetention - time.Hour)
	if _, err := s.MarkEventSeen(ctx, "recent"); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Hour + time.Millisecond)

	n, err := s.PruneEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("PruneEvents removed %d, want 1 (only this bot's)", n)
	}
	if again, _ := s.MarkEventSeen(ctx, "recent"); again {
		t.Error("recent event forgotten by prune")
	}
	if again, _ := s.MarkEventSeen(ctx, "old"); !again {
		t.Error("old event still remembered after prune")
	}
	if n, _ := other.PruneEvents(ctx); n != 1 {
		t.Errorf("the other bot's prune removed %d, want 1", n)
	}
}
