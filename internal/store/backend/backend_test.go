package backend

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/noi/sibot/internal/store"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]Target{
		"sibot.db":                      {Kind: SQLite, Path: "sibot.db"},
		"/data/sibot.db":                {Kind: SQLite, Path: "/data/sibot.db"},
		"sqlite:///data/sibot.db":       {Kind: SQLite, Path: "/data/sibot.db"},
		"sqlite://rel/sibot.db":         {Kind: SQLite, Path: "rel/sibot.db"},
		"firestore://my-project":        {Kind: Firestore, Project: "my-project"},
		"firestore://my-project/sibot":  {Kind: Firestore, Project: "my-project", Database: "sibot"},
		"firestore://my-project/sibot/": {},
		"firestore:///sibot":            {},
		"sqlite://":                     {},
		"postgres://x":                  {},
		"":                              {},
	} {
		got, err := Parse(in)
		if want == (Target{}) {
			if err == nil {
				t.Errorf("Parse(%q) = %+v, want an error", in, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
}

func TestOpenSQLite(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sibot.db")
	a, err := Open(ctx, "sqlite://"+path, Options{Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	if _, err := Open(ctx, path, Options{Exclusive: true}); !errors.Is(err, store.ErrLocked) {
		t.Errorf("second exclusive open of the same file: err = %v, want ErrLocked", err)
	}
}
