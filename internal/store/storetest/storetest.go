// Package storetest is the conformance suite every store.Store
// implementation must pass: the invariants written on the interface, checked
// the same way for each backend.
package storetest

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
)

// Options are what a test opens a Store with.
type Options struct {
	// Now is the store's clock.
	Now func() time.Time
	// Key is the master key; nil opens a store without one.
	Key *secret.Key
}

// Open opens a Store on the backend a NewBackend made. Every Store opened
// from one backend sees the same data, as two processes sharing one
// database would; the caller closes none of them (Open arranges it).
type Open func(t *testing.T, o Options) store.Store

// NewBackend makes a fresh, empty backend for one test.
type NewBackend func(t *testing.T) Open

// Run runs the whole suite.
func Run(t *testing.T, nb NewBackend) {
	tests := []struct {
		name string
		fn   func(*testing.T, Open)
	}{
		{"BotLifecycle", testBotLifecycle},
		{"BotResources", testBotResources},
		{"AgentVersions", testAgentVersions},
		{"SlackTokens", testSlackTokens},
		{"SlackTokensWrongKey", testSlackTokensWrongKey},
		{"DeleteBotForgets", testDeleteBotForgets},
		{"ChannelsAndUsers", testChannelsAndUsers},
		{"Settings", testSettings},
		{"ThreadLifecycle", testThreadLifecycle},
		{"ThreadKeyIncludesTeam", testThreadKeyIncludesTeam},
		{"CreateThreadConcurrent", testCreateThreadConcurrent},
		{"FinishTurnConcurrent", testFinishTurnConcurrent},
		{"ListIdleThreads", testListIdleThreads},
		{"ThreadsPerBot", testThreadsPerBot},
		{"ListAndFindThreads", testListAndFindThreads},
		{"MarkEventSeen", testMarkEventSeen},
		{"MarkEventSeenConcurrent", testMarkEventSeenConcurrent},
		{"MarkEventSeenAcrossStores", testMarkEventSeenAcrossStores},
		{"PruneEvents", testPruneEvents},
		{"GitHubApp", testGitHubApp},
		{"Repositories", testRepositories},
		{"Lease", testLease},
		{"BotStatus", testBotStatus},
		{"GCP", testGCP},
		{"WatchChanges", testWatchChanges},
		{"SharedData", testSharedData},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.fn(t, nb(t))
		})
	}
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

var t0 = time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)

func newKey(t *testing.T) *secret.Key {
	t.Helper()
	k, err := secret.Parse(secret.Generate())
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// openStore opens a store with a key and a clock at t0.
func openStore(t *testing.T, open Open) (store.Store, *clock) {
	t.Helper()
	c := &clock{t: t0}
	return open(t, Options{Now: c.now, Key: newKey(t)}), c
}

func key(root string) store.ThreadKey {
	return store.ThreadKey{TeamID: "T1", ChannelID: "C1", RootTS: root}
}

func createBot(t *testing.T, s store.Store, name string) store.Bot {
	t.Helper()
	b, err := s.CreateBot(context.Background(), store.Bot{ID: store.NewBotID(), Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func threadEqual(a, b store.Thread) bool {
	return a.Key == b.Key && a.SessionID == b.SessionID && a.StartedBy == b.StartedBy && a.Turns == b.Turns &&
		a.CreatedAt.Equal(b.CreatedAt) && a.LastActiveAt.Equal(b.LastActiveAt) && a.ArchivedAt.Equal(b.ArchivedAt) && a.SeenTS == b.SeenTS
}
