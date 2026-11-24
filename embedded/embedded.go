// Package embedded runs Latchkey inside a Go product, with no Latchkey
// service. The product's checks are function calls answered from its own
// snapshot, its kinds and purges go straight to its own Latchkey, and it
// may mount the management API on its own host for the admin UI and CLI.
package embedded

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
	"github.com/galaxy-io/latchkey/server"
)

// Latchkey is Latchkey inside a product. It is the product's Authorizer,
// Purger and DomainRegistrar, calling as the product's own identity,
// service:<domain>, which owns the product's domain and nothing else.
type Latchkey struct {
	srv  *server.Server
	self server.Local
}

// New builds Latchkey over store and loads its snapshot. The product opens
// store, migrates it in its own migration step and closes it after Run has
// returned: postgres.Open as latchkey_app, or sqlite.Open on latchkey.db.
// New refuses a schema that is behind. domain is the one the product's
// Registration pushes. auth authenticates calls to the API Mount serves.
func New(ctx context.Context, store datastore.Store, domain string, auth identity.Authenticator) (*Latchkey, error) {
	if auth == nil {
		return nil, errors.New("embedded: an authenticator is required")
	}
	if err := store.CheckSchema(ctx); err != nil {
		return nil, fmt.Errorf("embedded: %w", err)
	}
	self := engine.Subject{Type: engine.Service, ID: domain}
	srv, err := server.New(ctx, store, notSelf{auth, self}, server.Authority{Owners: map[string]engine.Subject{domain: self}})
	if err != nil {
		return nil, fmt.Errorf("embedded: %w", err)
	}
	return &Latchkey{srv: srv, self: srv.Local(identity.Caller{Subject: self})}, nil
}

// Run keeps the snapshot current with writes made elsewhere, such as
// another replica of the product, and saves new users, until ctx ends.
func (l *Latchkey) Run(ctx context.Context) { l.srv.Run(ctx) }

// Mount serves Latchkey's API on mux, for the admin UI and CLI. Every call
// is authenticated by the authenticator New was given and checked against
// its rule. A caller authenticated as the product's own identity is
// refused, so the owner's rights never reach anyone over the network.
func (l *Latchkey) Mount(mux *http.ServeMux) { l.srv.Mount(mux) }

// As calls the API in process as caller, under the same rules as a mounted
// call, such as an Admin's writes from the product's own code.
func (l *Latchkey) As(caller identity.Caller) server.Local { return l.srv.Local(caller) }

// CheckBatch answers the product's checks for any subject in any tenant.
func (l *Latchkey) CheckBatch(ctx context.Context, req *connect.Request[latchkeyv1.CheckBatchRequest]) (*connect.Response[latchkeyv1.CheckBatchResponse], error) {
	return l.self.CheckBatch(ctx, req)
}

// PurgeResource drops the bindings on a resource of one of the product's
// kinds after the product deleted it.
func (l *Latchkey) PurgeResource(ctx context.Context, req *connect.Request[latchkeyv1.PurgeResourceRequest]) (*connect.Response[latchkeyv1.PurgeResourceResponse], error) {
	return l.self.PurgeResource(ctx, req)
}

// RegisterDomain stores the product's kinds, as Registration.Push sends
// them.
func (l *Latchkey) RegisterDomain(ctx context.Context, req *connect.Request[latchkeyv1.RegisterDomainRequest]) (*connect.Response[latchkeyv1.RegisterDomainResponse], error) {
	return l.self.RegisterDomain(ctx, req)
}

// EnsureTenant provisions a tenant, with its first Admin when it is
// created.
func (l *Latchkey) EnsureTenant(ctx context.Context, req *connect.Request[latchkeyv1.EnsureTenantRequest]) (*connect.Response[latchkeyv1.EnsureTenantResponse], error) {
	return l.self.EnsureTenant(ctx, req)
}

// notSelf is the product's authenticator, refusing the product's own
// identity, which only calls in process.
type notSelf struct {
	identity.Authenticator
	self engine.Subject
}

func (a notSelf) Authenticate(ctx context.Context, h http.Header) (identity.Caller, error) {
	caller, err := a.Authenticator.Authenticate(ctx, h)
	if err == nil && caller.Subject == a.self {
		return identity.Caller{}, errors.New("embedded: the product's own identity calls only in process")
	}
	return caller, err
}
