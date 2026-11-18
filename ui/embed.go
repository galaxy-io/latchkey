//go:build embedui

package ui

import (
	"embed"
	"fmt"
	"io/fs"
	"net/http"
)

// Embedded reports whether this binary carries the UI build.
const Embedded = true

// buildFS is the Vite build output. `just ui-build` writes it.
//
//go:embed all:build
var buildFS embed.FS

// Handler serves the embedded UI, falling back to index.html, rendered with
// cfg, for client routes.
func Handler(cfg Config) (http.Handler, error) {
	build, err := fs.Sub(buildFS, "build")
	if err != nil {
		return nil, fmt.Errorf("ui: embedded build: %w", err)
	}
	handler, err := spaHandler(build, cfg)
	if err != nil {
		return nil, fmt.Errorf("ui: embedded build: %w", err)
	}
	return handler, nil
}
