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
	"go.opentelemetry.io/otel/metric"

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
	// DBRoles maps an owned domain to the Postgres role of the product
	// embedding Latchkey, which may purge the domain's bindings inside its
	// own transactions. Only embedded mode sets it. An owned domain missing
	// from it has its role cleared, so removing a role from configuration
	// takes the right away.
	DBRoles map[string]string
	// DirectoryOwner is the one caller DirectoryService accepts. The zero
	// value means none, and then nobody may call it.
	DirectoryOwner engine.Subject
}

// Store is what the server needs from a datastore: the policy reads behind
// the snapshot, the management API's reads, the instance's audit log, and
// the write paths.
type Store interface {
	datastore.Reader
	datastore.TenantReader
	datastore.InstanceAuditReader
	datastore.Writer
	datastore.DirectoryWriter
	datastore.DomainReader
}

// configActor is the audit actor for what configuration changes at startup.
var configActor = datastore.Actor{ID: "config"}

// Server serves the API. Its handlers are reachable only through Mount and
// Local, and both apply each RPC's rule, so no call skips it. Only Local,
// for a product calling in process, skips authentication.
type Server struct {
	store     Store
	auth      identity.Authenticator
	authority Authority
	snap      *snapshot.Holder
	jit       *jitSaver
	// pollInterval is how often Run brings the snapshot up to the database.
	pollInterval time.Duration
	// refreshTimeout bounds one poll, so a hung query cannot stop
	// confirmations, and with them every check, for good.
	refreshTimeout time.Duration
	// maxStaleness is how long the snapshot may go unconfirmed before
	// AuthorizationService answers Unavailable.
	maxStaleness time.Duration
	// auditInterval is how often Run maintains the audit log.
	auditInterval time.Duration
	// meters is where metrics go, and metrics the instruments made from it.
	meters  metric.MeterProvider
	metrics *metrics
}

// Option configures a Server.
type Option func(*Server)

// WithMaxStaleness sets how long the snapshot may go without being
// confirmed against the database before every check answers Unavailable,
// so a replica cut off from the database stops serving revoked access. The
// default is 5 minutes.
func WithMaxStaleness(d time.Duration) Option {
	return func(s *Server) { s.maxStaleness = d }
}

const (
	// reloadTimeout bounds the snapshot reload that follows a write.
	reloadTimeout = 5 * time.Second
	// pollInterval is how often Run checks the database for changes made
	// through other replicas, or missed here.
	pollInterval = 5 * time.Second
	// refreshTimeout is a Server's default refreshTimeout.
	refreshTimeout = 30 * time.Second
	// maxRequestBytes caps a request message. The largest request, a domain
	// push, is far smaller.
	maxRequestBytes = 4 << 20
	// defaultMaxStaleness is WithMaxStaleness's default.
	defaultMaxStaleness = 5 * time.Minute
	// auditInterval is a Server's default auditInterval. Partitions exist
	// two months ahead, so a missed day costs nothing.
	auditInterval = 24 * time.Hour
)

// New records the configured domain owners and database roles in the
// datastore, loads the policy snapshot and returns the server. A changed
// owner or role is audited with the actor "config". Every owner and
// operator, and the directory owner, must be a service.
func New(ctx context.Context, store Store, auth identity.Authenticator, authority Authority, opts ...Option) (*Server, error) {
	if auth == nil {
		return nil, errors.New("server: an authenticator is required")
	}
	for domain, owner := range authority.Owners {
		if owner.Type != engine.Service {
			return nil, fmt.Errorf("server: owner of %s is %s, not a service", domain, owner)
		}
	}
	for domain := range authority.DBRoles {
		if _, ok := authority.Owners[domain]; !ok {
			return nil, fmt.Errorf("server: %s has a database role and no owner", domain)
		}
	}
	for _, operator := range authority.Operators {
		if operator.Type != engine.Service {
			return nil, fmt.Errorf("server: operator %s is not a service", operator)
		}
	}
	if owner := authority.DirectoryOwner; owner != (engine.Subject{}) && owner.Type != engine.Service {
		return nil, fmt.Errorf("server: directory owner %s is not a service", owner)
	}
	s := &Server{
		store: store,
		auth:  auth,
		authority: Authority{
			Owners:         maps.Clone(authority.Owners),
			Operators:      slices.Clone(authority.Operators),
			DBRoles:        maps.Clone(authority.DBRoles),
			DirectoryOwner: authority.DirectoryOwner,
		},
		jit:            newJITSaver(store, jitRemembered, jitForget),
		pollInterval:   pollInterval,
		refreshTimeout: refreshTimeout,
		maxStaleness:   defaultMaxStaleness,
		auditInterval:  auditInterval,
	}
	for _, opt := range opts {
		opt(s)
	}
	s.metrics = newMetrics(s.meters, s.authority)
	s.snap = snapshot.New(store, snapshot.WithReloadObserver(s.metrics.reloaded))
	s.jit.saved = s.metrics.jitSubjects
	_, err := store.WriteInstance(ctx, configActor, func(tx datastore.InstanceTx) error {
		if err := tx.SetDomainOwners(ctx, s.authority.Owners); err != nil {
			return err
		}
		for _, domain := range slices.Sorted(maps.Keys(s.authority.Owners)) {
			if err := tx.SetDomainDBRole(ctx, domain, s.authority.DBRoles[domain]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("server: record domain owners and database roles: %w", err)
	}
	if err := s.snap.Load(ctx); err != nil {
		return nil, fmt.Errorf("server: %w", err)
	}
	return s, nil
}

// Run does the server's background work until ctx ends: it keeps the
// snapshot current, by polling and by listening for changes, saves
// just-in-time users and maintains the audit log. It returns once all of
// them have stopped. The snapshot's age and size are reported to metrics
// only while it runs.
func (s *Server) Run(ctx context.Context) {
	defer s.observeSnapshot()()
	var wg sync.WaitGroup
	wg.Go(func() { s.poll(ctx) })
	wg.Go(func() { s.listen(ctx) })
	wg.Go(func() { s.jit.run(ctx) })
	wg.Go(func() { s.maintainAudit(ctx) })
	wg.Wait()
}

// maintainAudit gives the audit log's months their partitions, at start and
// every auditInterval, for a store whose log needs it. It is one goroutine
// that ends with ctx, and each run is bounded by refreshTimeout. A failed
// run is logged and left to the next one.
func (s *Server) maintainAudit(ctx context.Context) {
	m, ok := s.store.(datastore.AuditMaintainer)
	if !ok {
		return
	}
	ticker := time.NewTicker(s.auditInterval)
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, s.refreshTimeout)
		err := m.MaintainAudit(runCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "audit log upkeep failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// poll keeps the snapshot current. Every pollInterval it reads every
// revision in one query and reloads what moved, which catches writes made
// through other replicas and any reload that failed here. A failed poll is
// logged and retried on the next tick.
func (s *Server) poll(ctx context.Context) {
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			before := s.snap.Current()
			s.refresh(ctx)
			s.changed(ctx, before, sourcePoll)
		}
	}
}

// refresh brings the whole snapshot up to the database, within
// refreshTimeout. A failure is logged and left to the next poll.
func (s *Server) refresh(ctx context.Context) {
	refreshCtx, cancel := context.WithTimeout(ctx, s.refreshTimeout)
	defer cancel()
	if err := s.snap.Refresh(refreshCtx); err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "snapshot refresh failed", "error", err)
	}
}

// listen applies the changes other replicas commit as the store reports
// them, for a store that can, so they are served without waiting for the
// next poll. It is one goroutine that ends with ctx. Changes are handled
// one at a time and each is bounded by reloadTimeout, or refreshTimeout
// for a resync. Polling continues either way and catches anything a
// change did not deliver.
func (s *Server) listen(ctx context.Context) {
	n, ok := s.store.(datastore.ChangeNotifier)
	if !ok {
		return
	}
	n.Changes(ctx, func(c datastore.Notification) { s.apply(ctx, c) })
}

// apply brings the snapshot up to one reported change. A change is only a
// hint: one the snapshot already has reads nothing, and any other reads the
// revisions once and reloads what they show has moved, so a forged change
// costs at most one revision read. A failure is logged and left to the
// next poll.
func (s *Server) apply(ctx context.Context, c datastore.Notification) {
	cur := s.snap.Current()
	if c.Resync {
		s.refresh(ctx)
		s.changed(ctx, cur, sourceResync)
		return
	}
	var tenants []string
	if c.Tenant == "" {
		if cur.InstanceRevision >= c.Revision {
			return
		}
	} else {
		if t, held := cur.Tenants[c.Tenant]; held && t.Revision >= c.Revision {
			return
		}
		tenants = []string{c.Tenant}
	}
	reloadCtx, cancel := context.WithTimeout(ctx, reloadTimeout)
	defer cancel()
	if err := s.snap.CatchUp(reloadCtx, tenants...); err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "reload after change failed", "tenant", c.Tenant, "error", err)
	}
	s.changed(ctx, cur, sourceNotify)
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
	mux.Handle(latchkeyv1connect.NewAuthorizationServiceHandler(authorizationService{s}, opts))
	mux.Handle(latchkeyv1connect.NewRoleServiceHandler(roleService{s}, opts))
	mux.Handle(latchkeyv1connect.NewBindingServiceHandler(bindingService{s}, opts))
	mux.Handle(latchkeyv1connect.NewGroupServiceHandler(groupService{s}, opts))
	mux.Handle(latchkeyv1connect.NewSubjectServiceHandler(subjectService{s}, opts))
	mux.Handle(latchkeyv1connect.NewAuditServiceHandler(auditService{s}, opts))
	mux.Handle(latchkeyv1connect.NewDirectoryServiceHandler(directoryService{s}, opts))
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

// reloadTenant is reloadKinds for one tenant and its access revision. It
// waits through the snapshot's AtLeast, so concurrent writes to one tenant
// share one load instead of queuing one each.
func (s *Server) reloadTenant(ctx context.Context, tenantID string, rev uint64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reloadTimeout)
	defer cancel()
	if _, err := s.snap.AtLeast(ctx, tenantID, rev, 0); err != nil {
		slog.ErrorContext(ctx, "reload after write failed", "tenant", tenantID, "error", err)
	}
}
