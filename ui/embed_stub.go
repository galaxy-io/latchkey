//go:build !embedui

package ui

import "net/http"

// Embedded reports whether this binary carries the UI build.
const Embedded = false

const stubPage = `<!doctype html>
<html lang="en">
  <head><meta charset="utf-8"><title>Latchkey</title></head>
  <body>
    <p>The Latchkey admin UI is not embedded in this binary.</p>
    <p>Build it into <code>ui/build</code> and build the server with <code>-tags embedui</code>.</p>
  </body>
</html>`

// Handler serves a placeholder page. Build with -tags embedui, after
// building ui/build, to serve the UI instead.
func Handler(Config) (http.Handler, error) {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		setSecurityHeaders(w.Header(), basePolicy)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(stubPage))
	}), nil
}
