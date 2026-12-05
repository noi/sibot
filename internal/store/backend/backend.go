// Package backend opens the store a database URL names:
//
//	sibot.db, /data/sibot.db     SQLite file (a plain path)
//	sqlite:///data/sibot.db      the same, as a URL
//	firestore://<project>        Firestore, the (default) database
//	firestore://<project>/<db>   Firestore, a named database
package backend

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/noi/sibot/internal/secret"
	"github.com/noi/sibot/internal/store"
	"github.com/noi/sibot/internal/store/firestore"
	"github.com/noi/sibot/internal/store/sqlite"
)

type Options struct {
	Key    *secret.Key
	Logger *slog.Logger
	// Exclusive takes the lease while opening, so a SQLite database is
	// refused at once (store.ErrLocked) while another process runs the
	// bots. Firestore ignores it: its lease is waited for with
	// AcquireLease.
	Exclusive bool
}

// Kind is "sqlite" or "firestore".
type Kind string

const (
	SQLite    Kind = "sqlite"
	Firestore Kind = "firestore"
)

// Target is what a database URL names.
type Target struct {
	Kind Kind
	// Path is the SQLite file.
	Path string
	// Project and Database are Firestore's; Database is empty for
	// "(default)".
	Project, Database string
}

func Parse(url string) (Target, error) {
	scheme, rest, ok := strings.Cut(url, "://")
	switch {
	case url == "":
		return Target{}, fmt.Errorf("database: empty")
	case !ok:
		return Target{Kind: SQLite, Path: url}, nil
	case scheme == "sqlite":
		if rest == "" {
			return Target{}, fmt.Errorf("database %q: no path", url)
		}
		return Target{Kind: SQLite, Path: rest}, nil
	case scheme == "firestore":
		project, db, _ := strings.Cut(rest, "/")
		if project == "" || strings.Contains(db, "/") {
			return Target{}, fmt.Errorf("database %q: want firestore://<project> or firestore://<project>/<database>", url)
		}
		return Target{Kind: Firestore, Project: project, Database: db}, nil
	}
	return Target{}, fmt.Errorf("database %q: unknown scheme %q (sqlite or firestore)", url, scheme)
}

func Open(ctx context.Context, url string, o Options) (store.Store, error) {
	t, err := Parse(url)
	if err != nil {
		return nil, err
	}
	if t.Kind == Firestore {
		return firestore.Open(ctx, firestore.Config{ProjectID: t.Project, DatabaseID: t.Database, Key: o.Key, Logger: o.Logger})
	}
	return sqlite.Open(ctx, sqlite.Config{Path: t.Path, Key: o.Key, Logger: o.Logger, Exclusive: o.Exclusive})
}
