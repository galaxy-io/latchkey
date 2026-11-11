package datastore

import "context"

// Store is an open Latchkey datastore. The server opens one at start and
// keeps it for its lifetime.
type Store interface {
	// Migrate applies pending migrations. On Postgres it needs owner
	// credentials.
	Migrate(ctx context.Context) error
	// CheckSchema fails when the database is behind this build. The server
	// calls it at start, before serving.
	CheckSchema(ctx context.Context) error
	Close() error
}
