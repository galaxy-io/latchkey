// Package datastore defines what the server needs from a Latchkey datastore.
// Postgres (datastore/postgres) and SQLite (datastore/sqlite) implement it.
package datastore

import (
	"context"
	"errors"
)

// ErrSchemaBehind means the database is missing migrations this build needs.
// Run `server -migrate` first, or Migrate from an embedding product.
var ErrSchemaBehind = errors.New("datastore: schema is behind this build; run server -migrate")

// Store is an open Latchkey datastore. The server opens one at start and
// keeps it for its lifetime.
type Store interface {
	// Migrate applies pending migrations. On Postgres it needs owner
	// credentials.
	Migrate(ctx context.Context) error
	// CheckSchema returns ErrSchemaBehind when the database lacks a
	// migration this build ships. It never migrates. A newer schema passes,
	// because every migration stays compatible with the previous release.
	CheckSchema(ctx context.Context) error
	Close() error
}
