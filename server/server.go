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
	"sync"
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
	// Operators may retire and restore kinds, provision tenants by hand and
	// read the instance-level audit log.
	Operators []engine.Subject
	// DirectoryOwner is the only caller DirectoryService accepts. Nil means
	// none, so directory sync is refused.
	DirectoryOwner *engine.Subject
}

// Store is what the server needs from a datastore: the policy reads behind
// the snapshot, the write paths, and the audit log.
type Store interface {
	datastore.Reader
	datastore.Writer
	datastore.DirectoryWriter
	datastore.AuditReader
	datastore.DomainReader
}

var (
	// configActor is the audit actor for what configuration changes at
	// startup.
	configActor = datastore.Actor{ID: "config"}
	// directoryActor is the audit actor for directory sync.
	directoryActor = datastore.Actor{ID: "directory"}
)

// Server serves the API. Its handlers are reachable only through Mount, so
// no call skips authentication or its rule.
type Server struct {
	store     Store
	auth      identity.Authenticator
	authority Authority
	snap      *snapshot.Holder
	// pollInterval is how often Run brings the snapshot up to the database.
	pollInterval time.Duration
	// revisionWait bounds a check's wait for min_revision and
	// min_instance_revision.
	revisionWait time.Duration
	// maxStaleness is how long the snapshot may go unconfirmed before checks
	// answer UNAVAILABLE.
	maxStaleness time.Duration
	// jit holds the just-in-time users already saved, or being saved, so a
	// user is saved once rather than on every check.
	jit sync.Map
}

const (
	// reloadTimeout bounds the snapshot reload that follows a write.
	reloadTimeout = 5 * time.Second
	// pollInterval is how often Run checks the database for changes made
	// through other replicas, or missed here.
	pollInterval = 5 * time.Second
	// revisionWait is how long a check waits for the snapshot to reach the
	// revision a caller wrote before it denies.
	revisionWait = 2 * time.Second
	// maxStaleness is how long a replica answers from a snapshot it cannot
	// confirm against the database. Past it, checks answer UNAVAILABLE, so
	// revoked access cannot outlive a database outage.
	maxStaleness = 5 * time.Minute
	// maxRequestBytes caps a request message. The largest request, a domain
	// push, is far smaller.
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
	var directoryOwner *engine.Subject
	if o := authority.DirectoryOwner; o != nil {
		if o.Type != engine.Service {
			return nil, fmt.Errorf("server: directory owner %s is not a service", *o)
		}
		directoryOwner = new(*o)
	}
	s := &Server{
		store: store,
		auth:  auth,
		authority: Authority{
			Owners:         maps.Clone(authority.Owners),
			Operators:      slices.Clone(authority.Operators),
			DirectoryOwner: directoryOwner,
		},
		snap:         snapshot.New(store),
		pollInterval: pollInterval,
		revisionWait: revisionWait,
		maxStaleness: maxStaleness,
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

// Run keeps the snapshot current until ctx ends. Every pollInterval it
// reads every revision in one query and reloads what moved, which catches
// writes made through other replicas and any reload that failed here. A
// failed poll is logged and retried on the next tick.
func (s *Server) Run(ctx context.Context) {
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.snap.Refresh(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "snapshot refresh failed", "error", err, "confirmed", s.snap.Confirmed())
			}
		}
	}
}

// Mount registers the API on mux. Every call is authenticated before its
// message is read, then checked against its rule.
func (s *Server) Mount(mux *http.ServeMux) {
	opts := connect.WithHandlerOptions(
		connect.WithRequestGate(s.authenticate),
		connect.WithInterceptors(guard{s}),
		connect.WithReadMaxBytes(maxRequestBytes),
	)
	mux.Handle(latchkeyv1connect.NewDomainServiceHandler(domainService{s}, opts))
	mux.Handle(latchkeyv1connect.NewTenantServiceHandler(tenantService{s}, opts))
	mux.Handle(latchkeyv1connect.NewRoleServiceHandler(roleService{s}, opts))
	mux.Handle(latchkeyv1connect.NewSubjectServiceHandler(subjectService{s}, opts))
	mux.Handle(latchkeyv1connect.NewGroupServiceHandler(groupService{s}, opts))
	mux.Handle(latchkeyv1connect.NewBindingServiceHandler(bindingService{s}, opts))
	mux.Handle(latchkeyv1connect.NewAuthorizationServiceHandler(authorizationService{s}, opts))
	mux.Handle(latchkeyv1connect.NewDirectoryServiceHandler(directoryService{s}, opts))
	mux.Handle(latchkeyv1connect.NewAuditServiceHandler(auditService{s}, opts))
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
