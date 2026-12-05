package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/storetest"
)

func TestConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T) storetest.Open {
		path := filepath.Join(t.TempDir(), "sibot.db")
		return func(t *testing.T, o storetest.Options) store.Store {
			t.Helper()
			s, err := Open(context.Background(), Config{Path: path, Now: o.Now, Key: o.Key})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			return s
		}
	})
}

func openFile(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), Config{Path: filepath.Join(t.TempDir(), "sibot.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func key(root string) store.ThreadKey {
	return store.ThreadKey{TeamID: "T1", ChannelID: "C1", RootTS: root}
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
	if _, err := a.Bot("").CreateThread(ctx, key("1.1"), "sess_1", "U1"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Bot("").GetThread(ctx, key("1.1")); err != nil {
		t.Errorf("GetThread on the same memory store: %v", err)
	}
	if _, err := b.Bot("").GetThread(ctx, key("1.1")); !errors.Is(err, store.ErrNotFound) {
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
	if _, err := s.Bot("").CreateThread(ctx, key("1.1"), "sess_1", "U1"); err != nil {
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
	s := openFile(t)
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

// Bots from before migration 3 keep whom they answered: their channel list
// stays the only channels, and a user list, when they had one, the only
// users.
func TestMigrateScopes(t *testing.T) {
	ctx := context.Background()
	db := openRaw(t, filepath.Join(t.TempDir(), "m.db"))
	if err := migrate(ctx, db, migrations[:2]); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`INSERT INTO bots (id, name, created_at, updated_at) VALUES ('a', 'open', 0, 0), ('b', 'closed', 0, 0)`,
		`INSERT INTO bot_channels (bot_id, channel_id, name, mode) VALUES ('a', 'C1', 'general', 'thread')`,
		`INSERT INTO bot_users (bot_id, user_id, name) VALUES ('b', 'U1', 'alice')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate(ctx, db, migrations); err != nil {
		t.Fatal(err)
	}
	got := map[string][2]string{}
	rows, err := db.Query(`SELECT id, channel_scope, user_scope FROM bots`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, ch, us string
		if err := rows.Scan(&id, &ch, &us); err != nil {
			t.Fatal(err)
		}
		got[id] = [2]string{ch, us}
	}
	if want := map[string][2]string{"a": {"listed", "all"}, "b": {"listed", "listed"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("scopes after migration = %v, want %v", got, want)
	}
	var name string
	if err := db.QueryRow(`SELECT name FROM bot_channels WHERE bot_id = 'a'`).Scan(&name); err != nil || name != "general" {
		t.Errorf("channel after migration: %q, %v", name, err)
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

// Nothing in the file reads as a secret, and swapping two sealed values
// doesn't hand one out as the other.
func TestSecretsSealed(t *testing.T) {
	ctx := context.Background()
	k, _ := secret.Parse(secret.Generate())
	path := filepath.Join(t.TempDir(), "sibot.db")
	s, err := Open(ctx, Config{Path: path, Key: k})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.CreateBot(ctx, store.Bot{ID: store.NewBotID(), Name: "alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSlack(ctx, a.ID, store.SlackApp{AppID: "A1"}, store.SlackTokens{BotToken: "xoxb-secret-bot", AppToken: "xapp-secret-app"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveGitHubApp(ctx, store.GitHubApp{AppID: 44, Slug: "x"}, []byte("-----BEGIN RSA PRIVATE KEY-----\nsecret\n")); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	raw := openRaw(t, path)
	var botTok, appTok, appKey []byte
	if err := raw.QueryRow(`SELECT bot_token, app_token FROM bot_slack`).Scan(&botTok, &appTok); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(botTok, []byte("xoxb")) || bytes.Contains(appTok, []byte("xapp")) {
		t.Error("token stored in the clear")
	}
	if err := raw.QueryRow(`SELECT private_key FROM github_app`).Scan(&appKey); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(appKey, []byte("secret")) {
		t.Error("private key stored in the clear")
	}
	if _, err := raw.Exec(`UPDATE bot_slack SET bot_token = app_token, app_token = bot_token`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	s2, err := Open(ctx, Config{Path: path, Key: k})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	if _, err := s2.GetSlackTokens(ctx, a.ID); !errors.Is(err, secret.ErrCorrupt) {
		t.Errorf("swapped tokens: err = %v, want secret.ErrCorrupt", err)
	}
}

// Exclusive takes the lease before migrating, and AcquireLease hands out
// the one already held.
func TestExclusive(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sibot.db")
	a, err := Open(ctx, Config{Path: path, Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, Config{Path: path, Exclusive: true}); !errors.Is(err, store.ErrLocked) {
		t.Errorf("second exclusive Open: err = %v, want ErrLocked", err)
	}
	// Tools that only read the database don't take the lock.
	shared, err := Open(ctx, Config{Path: path})
	if err != nil {
		t.Fatalf("non-exclusive Open beside an exclusive one: %v", err)
	}
	if _, err := shared.AcquireLease(ctx); !errors.Is(err, store.ErrLocked) {
		t.Errorf("lease beside an exclusive Open: err = %v, want ErrLocked", err)
	}
	_ = shared.Close()
	l, err := a.AcquireLease(ctx)
	if err != nil {
		t.Fatalf("AcquireLease after an exclusive Open: %v", err)
	}
	_ = l.Release(ctx)
	if _, err := a.AcquireLease(ctx); err != nil {
		t.Errorf("AcquireLease after release: %v", err)
	}
	_ = a.Close()
	b, err := Open(ctx, Config{Path: path, Exclusive: true})
	if err != nil {
		t.Fatalf("exclusive Open after the first closed: %v", err)
	}
	_ = b.Close()
}
