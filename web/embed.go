//go:build !noweb

// Package web embeds the built SvelteKit UI (web/build) into the binary.
// Build it first with `make web`, or compile with `-tags noweb` and run the
// Vite dev server during development.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:build
var files embed.FS

// FS returns the static UI files.
func FS() fs.FS {
	sub, _ := fs.Sub(files, "build")
	return sub
}
