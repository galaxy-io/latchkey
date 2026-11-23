// Package ui serves the Latchkey admin UI.
//
// The UI is a Vite and React app whose build goes in ui/build. By default
// Handler serves a placeholder page, so `go build ./...` needs no Node. A
// binary built with the embedui tag embeds ui/build and serves it instead.
//
// The server mounts Handler at / beside the API.
package ui
