package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noi/sibot/internal/client/agent"
)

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

func openFile(t *testing.T) (*Store, *clock) {
	t.Helper()
	return openAt(t, filepath.Join(t.TempDir(), "sibot.db"))
}

func openAt(t *testing.T, path string) (*Store, *clock) {
	t.Helper()
	c := &clock{t: t0}
	s, err := Open(context.Background(), Config{Path: path, Now: c.now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, c
}

func key(root string) ThreadKey {
	return ThreadKey{TeamID: "T1", ChannelID: "C1", RootTS: root}
}

func TestThreadLifecycle(t *testing.T) {
	ctx := context.Background()
	s, c := openFile(t)
	k := key("100.000001")

	if _, err := s.Bot("").GetThread(ctx, k); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetThread before create: err = %v, want ErrNotFound", err)
	}
	if err := s.Bot("").TouchThread(ctx, k); !errors.Is(err, ErrNotFound) {
		t.Fatalf("TouchThread before create: err = %v, want ErrNotFound", err)
	}
	if err := s.Bot("").MarkThreadArchived(ctx, k); !errors.Is(err, ErrNotFound) {
		t.Fatalf("MarkThreadArchived before create: err = %v, want ErrNotFound", err)
	}
	if err := s.Bot("").MarkThreadSeen(ctx, k, "100.000002"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("MarkThreadSeen before create: err = %v, want ErrNotFound", err)
	}

	created, err := s.Bot("").CreateThread(ctx, k, "sess_1")
	if err != nil {
		t.Fatal(err)
	}
	want := Thread{Key: k, SessionID: "sess_1", CreatedAt: t0, LastActiveAt: t0}
	if !threadEqual(created, want) {
		t.Errorf("CreateThread = %+v, want %+v", created, want)
	}
	got, err := s.Bot("").GetThread(ctx, k)
	if err != nil {
		t.Fatal(err)
	}
	if !threadEqual(got, want) {
		t.Errorf("GetThread = %+v, want %+v", got, want)
	}

	c.advance(time.Hour)
	if err := s.Bot("").TouchThread(ctx, k); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Bot("").GetThread(ctx, k); !got.LastActiveAt.Equal(t0.Add(time.Hour)) || !got.CreatedAt.Equal(t0) {
		t.Errorf("after touch: created %v, last active %v; want %v, %v", got.CreatedAt, got.LastActiveAt, t0, t0.Add(time.Hour))
	}
	if err := s.Bot("").MarkThreadSeen(ctx, k, "100.000002"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Bot("").GetThread(ctx, k); got.SeenTS != "100.000002" {
		t.Errorf("SeenTS = %q, want 100.000002", got.SeenTS)
	}

	if _, err := s.Bot("").CreateThread(ctx, k, "sess_2"); !errors.Is(err, ErrThreadActive) {
		t.Fatalf("CreateThread on active thread: err = %v, want ErrThreadActive", err)
	}
	if got, _ := s.Bot("").GetThread(ctx, k); got.SessionID != "sess_1" {
		t.Errorf("session after refused create = %q, want sess_1", got.SessionID)
	}

	c.advance(time.Hour)
	archivedAt := c.now()
	if err := s.Bot("").MarkThreadArchived(ctx, k); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Hour)
	if err := s.Bot("").MarkThreadArchived(ctx, k); err != nil {
		t.Fatalf("MarkThreadArchived twice: %v", err)
	}
	got, _ = s.Bot("").GetThread(ctx, k)
	if !got.Archived() || !got.ArchivedAt.Equal(archivedAt) {
		t.Errorf("ArchivedAt = %v, want %v (the first mark)", got.ArchivedAt, archivedAt)
	}

	renewed, err := s.Bot("").CreateThread(ctx, k, "sess_2")
	if err != nil {
		t.Fatalf("CreateThread on archived thread: %v", err)
	}
	want = Thread{Key: k, SessionID: "sess_2", CreatedAt: c.now(), LastActiveAt: c.now()}
	got, _ = s.Bot("").GetThread(ctx, k)
	if !threadEqual(renewed, want) || !threadEqual(got, want) {
		t.Errorf("after re-create: returned %+v, stored %+v, want %+v", renewed, got, want)
	}
}

func TestThreadKeyIncludesTeam(t *testing.T) {
	ctx := context.Background()
	s, _ := openFile(t)
	a := ThreadKey{TeamID: "T1", ChannelID: "C1", RootTS: "1.1"}
	b := ThreadKey{TeamID: "T2", ChannelID: "C1", RootTS: "1.1"}
	if _, err := s.Bot("").CreateThread(ctx, a, "sess_a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Bot("").CreateThread(ctx, b, "sess_b"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Bot("").GetThread(ctx, b); got.SessionID != "sess_b" {
		t.Errorf("GetThread(%v).SessionID = %q, want sess_b", b, got.SessionID)
	}
}

func TestCreateThreadConcurrent(t *testing.T) {
	ctx := context.Background()
	s, _ := openFile(t)
	const n = 20
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		winners []agent.SessionID
	)
	for i := range n {
		wg.Go(func() {
			id := agent.SessionID(fmt.Sprintf("sess_%d", i))
			_, err := s.Bot("").CreateThread(ctx, key("1.1"), id)
			switch {
			case err == nil:
				mu.Lock()
				winners = append(winners, id)
				mu.Unlock()
			case !errors.Is(err, ErrThreadActive):
				t.Errorf("CreateThread: %v", err)
			}
		})
	}
	wg.Wait()
	if len(winners) != 1 {
		t.Fatalf("%d CreateThread calls succeeded (%v), want 1", len(winners), winners)
	}
	if got, _ := s.Bot("").GetThread(ctx, key("1.1")); got.SessionID != winners[0] {
		t.Errorf("stored session %q, want the winner %q", got.SessionID, winners[0])
	}
}

func TestListIdleThreads(t *testing.T) {
	ctx := context.Background()
	s, c := openFile(t)
	const idle = 72 * time.Hour

	// Created 100h, 80h, 75h, 72h and 10h before the check.
	for _, root := range []string{"old", "archived", "mid", "exact", "fresh"} {
		if _, err := s.Bot("").CreateThread(ctx, key(root), agent.SessionID("sess_"+root)); err != nil {
			t.Fatal(err)
		}
		switch root {
		case "old":
			c.advance(20 * time.Hour)
		case "archived":
			if err := s.Bot("").MarkThreadArchived(ctx, key(root)); err != nil {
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

	got, err := s.Bot("").ListIdleThreads(ctx, idle)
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
	if err := s.Bot("").TouchThread(ctx, key("old")); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Bot("").ListIdleThreads(ctx, idle)
	if len(got) != 2 || got[0].Key.RootTS != "mid" {
		t.Errorf("after touching old: %+v", got)
	}

	none, err := s.Bot("").ListIdleThreads(ctx, 1000*time.Hour)
	if err != nil || none != nil {
		t.Errorf("ListIdleThreads(1000h) = %v, %v; want nil, nil", none, err)
	}
}

func TestMarkEventSeen(t *testing.T) {
	ctx := context.Background()
	s, _ := openFile(t)

	for i, want := range []bool{true, false, false} {
		got, err := s.Bot("").MarkEventSeen(ctx, "Ev1")
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("call %d: MarkEventSeen(Ev1) = %v, want %v", i+1, got, want)
		}
	}
	if first, _ := s.Bot("").MarkEventSeen(ctx, "Ev2"); !first {
		t.Error("MarkEventSeen(Ev2) = false, want true")
	}
	if _, err := s.Bot("").MarkEventSeen(ctx, ""); err == nil {
		t.Error("MarkEventSeen(\"\"): no error")
	}
}

func TestMarkEventSeenConcurrent(t *testing.T) {
	ctx := context.Background()
	s, _ := openFile(t)
	const ids, callers = 10, 16

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first = map[string]int{}
	)
	for i := range ids * callers {
		id := fmt.Sprintf("Ev%d", i%ids)
		wg.Go(func() {
			ok, err := s.Bot("").MarkEventSeen(ctx, id)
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

// Two Stores on one file stand in for two processes sharing the database.
func TestMarkEventSeenAcrossConnections(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sibot.db")
	a, _ := openAt(t, path)
	b, _ := openAt(t, path)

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
			ok, err := st.Bot("").MarkEventSeen(ctx, "Ev1")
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

func TestPruneEvents(t *testing.T) {
	ctx := context.Background()
	s, c := openFile(t)

	if _, err := s.Bot("").MarkEventSeen(ctx, "old"); err != nil {
		t.Fatal(err)
	}
	c.advance(EventRetention - time.Hour)
	if _, err := s.Bot("").MarkEventSeen(ctx, "recent"); err != nil {
		t.Fatal(err)
	}
	c.advance(time.Hour + time.Millisecond)

	n, err := s.Bot("").PruneEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("PruneEvents removed %d, want 1", n)
	}
	if again, _ := s.Bot("").MarkEventSeen(ctx, "recent"); again {
		t.Error("recent event forgotten by prune")
	}
	if again, _ := s.Bot("").MarkEventSeen(ctx, "old"); !again {
		t.Error("old event still remembered after prune")
	}
}

func TestProvision(t *testing.T) {
	ctx := context.Background()
	s, c := openFile(t)

	if _, err := s.GetProvision(ctx, "assistant"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetProvision before save: err = %v, want ErrNotFound", err)
	}

	p := Provision{
		Name:            "assistant",
		Agent:           agent.AgentRef{ID: "agent_1", Version: 1},
		AgentHash:       "sha256:aaa",
		EnvironmentID:   "env_1",
		EnvironmentHash: "sha256:bbb",
	}
	if err := s.SaveProvision(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetProvision(ctx, "assistant")
	if err != nil {
		t.Fatal(err)
	}
	p.UpdatedAt = t0.Local()
	if got != p {
		t.Errorf("GetProvision = %+v, want %+v", got, p)
	}

	c.advance(time.Hour)
	p.Agent.Version, p.AgentHash, p.UpdatedAt = 2, "sha256:ccc", c.now().Local()
	if err := s.SaveProvision(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetProvision(ctx, "assistant"); got != p {
		t.Errorf("after update: %+v, want %+v", got, p)
	}

	for _, bad := range []Provision{
		{Agent: p.Agent, EnvironmentID: "env_1"},
		{Name: "x", EnvironmentID: "env_1"},
		{Name: "x", Agent: p.Agent},
	} {
		if err := s.SaveProvision(ctx, bad); err == nil {
			t.Errorf("SaveProvision(%+v): no error", bad)
		}
	}
}

func TestMemory(t *testing.T) {
	ctx := context.Background()
	open := func() *Store {
		s, err := Open(ctx, Config{Path: Memory})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	a, b := open(), open()
	if _, err := a.Bot("").CreateThread(ctx, key("1.1"), "sess_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Bot("").GetThread(ctx, key("1.1")); err != nil {
		t.Errorf("GetThread on the same memory store: %v", err)
	}
	if _, err := b.Bot("").GetThread(ctx, key("1.1")); !errors.Is(err, ErrNotFound) {
		t.Errorf("another memory store sees the thread: err = %v", err)
	}
}

func TestReopenKeepsData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sibot.db")
	s, err := Open(ctx, Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Bot("").CreateThread(ctx, key("1.1"), "sess_1"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	s, err = Open(ctx, Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if got, err := s.Bot("").GetThread(ctx, key("1.1")); err != nil || got.SessionID != "sess_1" {
		t.Errorf("after reopen: %+v, %v", got, err)
	}
}

func TestPragmas(t *testing.T) {
	s, _ := openFile(t)
	ctx := context.Background()
	for pragma, want := range map[string]string{
		"journal_mode": "wal",
		"busy_timeout": "5000",
		"synchronous":  "1", // NORMAL
		"foreign_keys": "1",
		"user_version": fmt.Sprint(len(migrations)),
	} {
		var got string
		if err := s.db.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("PRAGMA %s = %s, want %s", pragma, got, want)
		}
	}
}

func TestOpenRejectsBadPath(t *testing.T) {
	for _, path := range []string{"", "a?b.db", "a#b.db"} {
		if _, err := Open(context.Background(), Config{Path: path}); err == nil {
			t.Errorf("Open(%q): no error", path)
		}
	}
}

func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func userVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestMigrateUpgradesInPlace(t *testing.T) {
	ctx := context.Background()
	db := openRaw(t, filepath.Join(t.TempDir(), "m.db"))
	v1 := []string{`CREATE TABLE notes (body TEXT NOT NULL) STRICT`}
	v2 := append(v1, `ALTER TABLE notes ADD COLUMN author TEXT NOT NULL DEFAULT 'unknown'`)

	if err := migrate(ctx, db, v1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO notes (body) VALUES ('kept')`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, v2); err != nil {
		t.Fatal(err)
	}
	if v := userVersion(t, db); v != 2 {
		t.Errorf("user_version = %d, want 2", v)
	}
	var body, author string
	if err := db.QueryRow(`SELECT body, author FROM notes`).Scan(&body, &author); err != nil {
		t.Fatal(err)
	}
	if body != "kept" || author != "unknown" {
		t.Errorf("row after upgrade = (%q, %q), want (kept, unknown)", body, author)
	}
	// Up to date: running again must not re-apply the ALTER, which would fail.
	if err := migrate(ctx, db, v2); err != nil {
		t.Errorf("migrate when up to date: %v", err)
	}
}

// A thread from schema 1 keeps its row and starts with no seen message.
func TestMigrateThreadsFromV1(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sibot.db")
	db := openRaw(t, path)
	if err := migrate(ctx, db, migrations[:1]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO threads (team_id, channel_id, root_ts, session_id, created_at, last_active_at)
VALUES ('T1', 'C1', '100.000001', 'sess_1', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	s, _ := openAt(t, path)
	got, err := s.Bot("").GetThread(ctx, key("100.000001"))
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != "sess_1" || got.SeenTS != "" {
		t.Errorf("thread = %+v", got)
	}
}

func TestMigrateFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	db := openRaw(t, filepath.Join(t.TempDir(), "m.db"))
	ms := []string{
		`CREATE TABLE a (x INTEGER) STRICT`,
		`CREATE TABLE b (x INTEGER) STRICT; CREATE TABLE a (x INTEGER) STRICT`,
	}
	if err := migrate(ctx, db, ms); err == nil {
		t.Fatal("migrate with a failing step: no error")
	}
	if v := userVersion(t, db); v != 1 {
		t.Errorf("user_version = %d, want 1 (the failed step rolled back)", v)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name = 'b'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("table b from the failed step exists")
	}
}

func TestOpenRefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sibot.db")
	db := openRaw(t, path)
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", len(migrations)+1)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	_, err := Open(context.Background(), Config{Path: path})
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("Open on a newer schema: err = %v, want one saying it's newer", err)
	}
}

func threadEqual(a, b Thread) bool {
	return a.Key == b.Key && a.SessionID == b.SessionID &&
		a.CreatedAt.Equal(b.CreatedAt) && a.LastActiveAt.Equal(b.LastActiveAt) && a.ArchivedAt.Equal(b.ArchivedAt) && a.SeenTS == b.SeenTS
}
