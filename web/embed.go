// Package web holds the built admin UI (web/dist) for the sibot binary.
//
// dist/ is committed holding only .gitkeep (public/.gitkeep puts it back on
// every build), so the binary builds before `npm run build` has run; it then
// has no UI, and sibot says how to build one.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// UI returns the built admin UI, or ok false if dist has no index.html.
func UI() (ui fs.FS, ok bool) {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, false
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil, false
	}
	return sub, true
}
