// Package server is Latchkey's ConnectRPC API. Every request is
// authenticated, then checked against the call rule for its RPC, and only
// then reaches a handler. Handlers write through the datastore and read from
// the policy snapshot.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"time"

	"connectrpc.com/connect"

	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
	"github.com/galaxy-io/latchkey/snapshot"
)

// Authority is who holds instance-level rights, from configuration. Each is
// a service identity as the authenticator reports it, outside any tenant.
type Authority struct {
	// Owners maps each domain to the one caller that may register its kinds.
	// It is the only source of domain owners.
	Owners map[string]engine.Subject
	// Operators may retire and restore kinds and provision tenants by hand.
	Operators []engine.Subject
}

// Store is what the server needs from a datastore: the policy reads behind
// the snapshot, and the write path.
type Store interface {
	datastore.Reader
	datastore.Writer
}

// configActor is the audit actor for what configuration changes at startup.
var configActor = datastore.Actor{ID: "config"}

// Server serves the API. Its handlers are reachable only through Mount, so
// no call skips authentication or its rule.
type Server struct {
	store     Store
	auth      identity.Authenticator
	authority Authority
	snap      *snapshot.Holder
}

const (
	// reloadTimeout bounds the snapshot reload that follows a write.
	reloadTimeout = 5 * time.Second
	// maxRequestBytes caps a request message. Connect reads the message
	// before the guard runs, so the cap protects against unauthenticated
	// callers too. The largest request, a domain push, is far smaller.
	maxRequestBytes = 4 << 20
)

// New records the configured domain owners in the datastore, loads the
// policy snapshot and returns the server. A changed owner is audited with
// the actor "config". Every owner and operator must be a service.
func New(ctx context.Context, store Store, auth identity.Authenticator, authority Authority) (*Server, error) {
	if auth == nil {
		return nil, errors.New("server: an authenticator is required")
	}
	for domain, owner := range authority.Owners {
		if owner.Type != engine.Service {
			return nil, fmt.Errorf("server: owner of %s is %s, not a service", domain, owner)
		}
	}
	for _, operator := range authority.Operators {
		if operator.Type != engine.Service {
			return nil, fmt.Errorf("server: operator %s is not a service", operator)
		}
	}
	s := &Server{
		store: store,
		auth:  auth,
		authority: Authority{
			Owners:    maps.Clone(authority.Owners),
			Operators: slices.Clone(authority.Operators),
		},
		snap: snapshot.New(store),
	}
	_, err := store.WriteInstance(ctx, configActor, func(tx datastore.InstanceTx) error {
		return tx.SetDomainOwners(ctx, s.authority.Owners)
	})
	if err != nil {
		return nil, fmt.Errorf("server: record domain owners: %w", err)
	}
	if err := s.snap.Load(ctx); err != nil {
		return nil, fmt.Errorf("server: %w", err)
	}
	return s, nil
}

// Mount registers the API on mux, every service behind the guard.
func (s *Server) Mount(mux *http.ServeMux) {
	opts := connect.WithHandlerOptions(connect.WithInterceptors(guard{s}), connect.WithReadMaxBytes(maxRequestBytes))
	mux.Handle(latchkeyv1connect.NewDomainServiceHandler(domainService{s}, opts))
	mux.Handle(latchkeyv1connect.NewTenantServiceHandler(tenantService{s}, opts))
}

// reloadKinds reloads the snapshot's kinds when it is behind rev, the
// instance revision a write just returned, so the replica that took a write
// serves it at once. The write is already committed, so the reload outlives
// a caller that hangs up, and a failed reload is only logged.
func (s *Server) reloadKinds(ctx context.Context, rev uint64) {
	if s.snap.Current().InstanceRevision >= rev {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reloadTimeout)
	defer cancel()
	if err := s.snap.ReloadKinds(ctx); err != nil {
		slog.ErrorContext(ctx, "reload after write failed", "error", err)
	}
}

// reloadTenant is reloadKinds for one tenant and its access revision.
func (s *Server) reloadTenant(ctx context.Context, tenantID string, rev uint64) {
	if t, ok := s.snap.Current().Tenants[tenantID]; ok && t.Revision >= rev {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reloadTimeout)
	defer cancel()
	if err := s.snap.ReloadTenant(ctx, tenantID); err != nil {
		slog.ErrorContext(ctx, "reload after write failed", "tenant", tenantID, "error", err)
	}
}
