// Package web embeds the built web UI (ADR-105). `make web` writes dist/; a
// server built without it has no index.html there and serves no UI.
package web

import (
	"embed"
	"io/fs"
)

// The directory holds a tracked placeholder, so the package builds before the
// UI does.
//
//go:embed all:dist
var dist embed.FS

// Files returns the built UI, rooted at its index.html.
func Files() (fs.FS, error) { return fs.Sub(dist, "dist") }
