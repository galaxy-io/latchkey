// Package latchkey is how a product enforces Latchkey. A Registration
// compiles the product's Latchkey annotations once, at startup: the kinds its
// domain pushes to Latchkey, and what each RPC requires, which the
// interceptor enforces.
//
// The package depends only on the standard library, Latchkey's generated
// API, Connect, protobuf and golang.org/x/mod's semver, so products take on
// little. A test enforces that. It never imports the rest of
// Latchkey, such as the engine or the server: those may import it, as
// embedded mode will, so the dependency only ever points this way and no
// import cycle can form.
package latchkey

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/mod/semver"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// DomainRegistrar is the one RPC registration needs.
// latchkeyv1connect.DomainServiceClient satisfies it, and embedded mode
// supplies one that runs in process. RegisterDomain must return soon after
// its context ends: PushUntilDone's per-attempt deadline and its shutdown
// both rely on that, and it never starts another attempt while one runs.
type DomainRegistrar interface {
	RegisterDomain(context.Context, *connect.Request[latchkeyv1.RegisterDomainRequest]) (*connect.Response[latchkeyv1.RegisterDomainResponse], error)
}

// Option configures a Registration.
type Option func(*options)

type options struct {
	retiredKinds   []string
	retiredActions map[string][]latchkeyv1.Action
}

// WithRetiredKinds retires kinds the product no longer has. Latchkey refuses
// the push while a role or binding still names one. Old pods still checking
// a retired kind during the rollout are denied for it, so retire it in the
// release after the one that stops using it.
func WithRetiredKinds(kinds ...string) Option {
	return func(o *options) { o.retiredKinds = append(o.retiredKinds, kinds...) }
}

// WithRetiredActions retires actions a kind no longer supports. Latchkey
// refuses the push while a custom role still names one. Retire an action in
// the release after the one that stops using it, since a check naming it
// fails its whole batch.
func WithRetiredActions(kind string, actions ...latchkeyv1.Action) Option {
	return func(o *options) {
		if o.retiredActions == nil {
			o.retiredActions = map[string][]latchkeyv1.Action{}
		}
		o.retiredActions[kind] = append(o.retiredActions[kind], actions...)
	}
}

// Backoff for PushUntilDone: the first retry waits firstPushWait, and each
// later one twice as long, up to longestPushWait. Each attempt gets
// pushAttemptTimeout, so a server that accepts the call and never answers
// costs one attempt, not the loop.
const (
	pushAttemptTimeout = 10 * time.Second
	firstPushWait      = time.Second
	longestPushWait    = 30 * time.Second
)

// Registration is a product's compiled annotations. It is safe for
// concurrent use.
type Registration struct {
	push *latchkeyv1.RegisterDomainRequest // never changed; each push sends a clone
	// methods is every annotated method by procedure, /pkg.Service/Method.
	// It is filled once by NewRegistration and never grows or shrinks, so it
	// holds exactly the methods of the services passed in, plus
	// CallCheckService's, which every product may mount.
	methods map[string]*method
	ready   atomic.Bool
	log     *slog.Logger // nil means slog.Default() at the time of logging

	firstWait, longestWait time.Duration
	attemptTimeout         time.Duration
	sleep                  func(context.Context, time.Duration) bool // waits, false when ctx ended first
}

// NewRegistration reads the Latchkey annotations on a product's services
// and compiles them once: the domain's display name, logo and kinds to push,
// and each method's requirements for the interceptor. The display name and
// logo come from the (latchkey.v1.domain) option on the services' files.
// The product passes its services explicitly, so protos pulled in from
// dependencies are never scanned. version is the semver of the product's
// build, with or without the leading v, such as 1.4.2 or v1.4.2-rc.1, as the
// server reads it. Latchkey ignores a push older than the newest it has seen.
//
// An error means the annotations are wrong and the product must refuse to
// start. It lists every problem, not only the first. With an invalid domain
// it checks no service or retirement, since every kind is judged against
// the domain.
func NewRegistration(domain, version string, services []protoreflect.ServiceDescriptor, opts ...Option) (*Registration, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	c := newCompiler(domain)
	switch {
	case version == "":
		c.fail("", "the version is empty")
	case !isSemver(version):
		c.fail("", "version %q is not semver, such as 1.4.2 or v1.4.2", version)
	}
	if len(services) == 0 {
		c.fail("", "no services were passed")
	}
	switch {
	case domain == "":
		c.fail("", "the domain is empty")
	case !namePattern.MatchString(domain) || domain == "latchkey":
		c.fail("", "domain %q is not a lowercase name, or is reserved", domain)
	default:
		// Every kind is judged against the domain, so a bad domain would
		// refuse them all and bury the one real problem.
		c.compile(services)
		c.checkRetired(o)
	}
	if err := c.err(); err != nil {
		return nil, err
	}

	push := &latchkeyv1.RegisterDomainRequest{
		Domain:       domain,
		Version:      version,
		RetiredKinds: slices.Compact(slices.Sorted(slices.Values(o.retiredKinds))),
		DisplayName:  c.display.GetDisplayName(),
		LogoUrl:      c.display.GetLogoUrl(),
	}
	for _, name := range slices.Sorted(maps.Keys(c.kinds)) {
		push.Kinds = append(push.Kinds, c.kinds[name])
	}
	for kind, actions := range o.retiredActions {
		if push.RetiredActions == nil {
			push.RetiredActions = map[string]*latchkeyv1.ActionList{}
		}
		push.RetiredActions[kind] = &latchkeyv1.ActionList{Actions: sortedActions(actions)}
	}
	c.methods[callCheckProcedure] = callCheckMethod()
	return &Registration{push: push, methods: c.methods, firstWait: firstPushWait, longestWait: longestPushWait, attemptTimeout: pushAttemptTimeout, sleep: sleep}, nil
}

// isSemver reports whether the server will accept version, which it reads
// as semver with or without the leading v (canonicalVersion in
// datastore/internal/write). Refusing anything else here fails the product
// at startup, not on every push.
func isSemver(version string) bool {
	if !strings.HasPrefix(version, "v") {
		version = "v" + version
	}
	return semver.IsValid(version)
}

// Push sends the domain's kinds once with RegisterDomain. A push that
// changes nothing writes nothing, so pushing on every boot is free.
//
// A registrar that panics, such as a nil pointer wired in before it was set,
// fails the push with an error instead, since a push usually runs in its own
// goroutine where a panic would end the product.
func (r *Registration) Push(ctx context.Context, d DomainRegistrar) (err error) {
	if d == nil {
		return errNoRegistrar
	}
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("%w: %v", errRegistrarPanicked, p)
		}
	}()
	// A clone, so a registrar that keeps or changes the request cannot race
	// another push.
	msg := proto.CloneOf(r.push)
	if _, err := d.RegisterDomain(ctx, connect.NewRequest(msg)); err != nil {
		return err
	}
	r.ready.Store(true)
	return nil
}

// PushUntilDone pushes, retrying with backoff until a push succeeds or ctx
// ends, and then returns. Products run it in its own goroutine, which lives
// no longer than that. A failed push never panics or exits: the product
// keeps running, and stays unready. Each failure is logged with slog's
// default logger, at error level when it needs someone to fix something
// (the domain has no owner, the caller is not it, or the push is invalid)
// and at warning level otherwise. Both are retried, since the fix may land
// on the server. Each attempt has its own deadline, and one that runs out
// is retried like any outage. A nil d is logged and returns at once, and so
// does an ended ctx, before any attempt.
func (r *Registration) PushUntilDone(ctx context.Context, d DomainRegistrar) {
	if d == nil {
		r.logger().ErrorContext(ctx, "latchkey: registering the domain has no DomainRegistrar", "domain", r.push.GetDomain())
		return
	}
	wait := r.firstWait
	for ctx.Err() == nil {
		err := r.attempt(ctx, d)
		if err == nil || ctx.Err() != nil {
			return
		}
		tel().pushFailures.Add(ctx, 1)
		level := slog.LevelWarn
		if needsAFix(err) {
			level = slog.LevelError
		}
		r.logger().Log(ctx, level, "latchkey: registering the domain failed, retrying",
			"domain", r.push.GetDomain(), "retry_in", wait, "error", err)
		if !r.sleep(ctx, wait) {
			return
		}
		wait = min(2*wait, r.longestWait)
	}
}

// logger is the logger for the next message: r.log, or slog's default as it
// is now, so a product that sets its default after starting the push still
// gets the messages.
func (r *Registration) logger() *slog.Logger {
	if r.log != nil {
		return r.log
	}
	return slog.Default()
}

// attempt is one Push under its own deadline.
func (r *Registration) attempt(ctx context.Context, d DomainRegistrar) error {
	ctx, cancel := context.WithTimeout(ctx, r.attemptTimeout)
	defer cancel()
	return r.Push(ctx, d)
}

// needsAFix reports whether a push failed for a reason retrying alone will
// not clear: the domain has no owner, the caller is not it, the push is
// invalid, the server has no DomainService, or the registrar panicked.
func needsAFix(err error) bool {
	switch connect.CodeOf(err) {
	case connect.CodeInvalidArgument, connect.CodeNotFound, connect.CodePermissionDenied,
		connect.CodeUnauthenticated, connect.CodeFailedPrecondition, connect.CodeUnimplemented:
		return true
	case connect.CodeUnknown:
		// A panicking registrar is a bug to fix, not an outage.
		return errors.Is(err, errRegistrarPanicked)
	}
	return false
}

// sleep waits for d, and reports false if ctx ends first.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// Manifest is the push as protobuf JSON, the file latchkey register -f
// reads, so a build's kinds can be checked against a server with --dry-run
// before it ships. The same push always gives the same bytes, so the file
// can be committed.
func (r *Registration) Manifest() ([]byte, error) {
	raw, err := protojson.Marshal(r.push)
	if err != nil {
		return nil, err
	}
	// protojson varies its spacing between builds on purpose, and
	// encoding/json does not.
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// Domain is the domain the registration pushes.
func (r *Registration) Domain() string { return r.push.GetDomain() }

// Ready reports whether a push has succeeded, for the product's readiness
// probe.
func (r *Registration) Ready() bool { return r.ready.Load() }

// Procedures lists every annotated method as Connect names it,
// /pkg.Service/Method, in order, with CallCheckService's CheckCalls.
func (r *Registration) Procedures() []string {
	return slices.Sorted(maps.Keys(r.methods))
}

var (
	// errProblems wraps the problems NewRegistration found.
	errProblems = errors.New("latchkey annotations")
	// errNoRegistrar is Push given a nil DomainRegistrar.
	errNoRegistrar = errors.New("latchkey: no DomainRegistrar to push with")
	// errRegistrarPanicked is a DomainRegistrar that panicked during a push.
	errRegistrarPanicked = errors.New("latchkey: the DomainRegistrar panicked")
)
