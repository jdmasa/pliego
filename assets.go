// Package pliego embeds the web UI so the single executable can serve it.
package pliego

import (
	"embed"
	"io/fs"
)

// The UI lives in web/ (index.html, css/, js/, img/). Only those paths are
// served; see internal/server.
//
//go:embed all:web
var webFiles embed.FS

// WebFS returns the embedded UI rooted at web/.
func WebFS() fs.FS {
	sub, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err)
	}
	return sub
}
