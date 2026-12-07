//go:build noweb

package web

import (
	"io/fs"
	"testing/fstest"
)

// FS returns an empty filesystem; the UI is served by the Vite dev server.
func FS() fs.FS { return fstest.MapFS{} }
