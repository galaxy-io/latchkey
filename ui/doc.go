// Package ui serves the Latchkey admin UI.
//
// The UI is the Vite and React app in this directory. By default Handler
// serves a placeholder page, so `go build ./...` needs no Node. To embed the
// real UI, build it into ui/build and compile with the embedui tag:
//
//	just build
//
// The server mounts Handler at / beside the API.
package ui
