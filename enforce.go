package latchkey

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// Authorizer answers checks. latchkeyv1connect.AuthorizationServiceClient
// satisfies it, and embedded mode will supply one that runs in process. It
// must return soon after its context ends.
type Authorizer interface {
	CheckBatch(context.Context, *connect.Request[latchkeyv1.CheckBatchRequest]) (*connect.Response[latchkeyv1.CheckBatchResponse], error)
}

// Purger drops a deleted resource's bindings.
// latchkeyv1connect.BindingServiceClient satisfies it.
type Purger interface {
	PurgeResource(context.Context, *connect.Request[latchkeyv1.PurgeResourceRequest]) (*connect.Response[latchkeyv1.PurgeResourceResponse], error)
}

// CallerFunc reports who a request is from: the tenant id provisioning uses,
// such as Filament's TenantExternalID, and the subject, user:<id> or
// service:<id> for a machine user. ok is false when there is no caller.
type CallerFunc func(ctx context.Context) (tenant string, subject *latchkeyv1.Subject, ok bool)

// ParentResolver returns the id of the kind a resolve_parent requirement
// checks, the top of the chain for a grandchild, for a child id within the
// tenant. An error or an empty id denies.
type ParentResolver func(ctx context.Context, tenant, childID string) (string, error)

// Defaults and limits of the interceptor's options.
const (
	DefaultCheckTimeout     = 500 * time.Millisecond
	DefaultDecisionCacheTTL = 2 * time.Second
	MaxDecisionCacheTTL     = 30 * time.Second
	DefaultRecheckInterval  = 60 * time.Second
	MaxRecheckInterval      = 5 * time.Minute
)

// maxChecks is the most checks one request may need, CheckBatch's limit.
const maxChecks = 1000

// InterceptorOption configures an Interceptor.
type InterceptorOption func(*interceptorOptions)

type interceptorOptions struct {
	resolvers map[string]ParentResolver
	timeout   time.Duration
	ttl       time.Duration
	recheck   time.Duration
	purger    Purger
}

// WithParentResolver resolves the parent of childKind for every
// resolve_parent requirement that names it. Interceptor refuses to build
// when such a requirement has no resolver.
func WithParentResolver(childKind string, resolve ParentResolver) InterceptorOption {
	return func(o *interceptorOptions) { o.resolvers[childKind] = resolve }
}

// WithCheckTimeout bounds each call to the Authorizer. 500 ms by default.
func WithCheckTimeout(d time.Duration) InterceptorOption {
	return func(o *interceptorOptions) { o.timeout = d }
}

// WithDecisionCacheTTL caches decisions for d, 2 seconds by default and at
// most 30. Zero turns the cache off. Embedded mode never caches.
func WithDecisionCacheTTL(d time.Duration) InterceptorOption {
	return func(o *interceptorOptions) { o.ttl = d }
}

// WithRecheckInterval rechecks open streams every d, 60 seconds by default
// and at most 5 minutes.
func WithRecheckInterval(d time.Duration) InterceptorOption {
	return func(o *interceptorOptions) { o.recheck = d }
}

// WithPurger purges a resource's bindings after a delete succeeds. Without
// it nothing is purged, which grants nothing, since ids are never reused.
func WithPurger(p Purger) InterceptorOption {
	return func(o *interceptorOptions) { o.purger = p }
}

// Interceptor enforces a Registration's compiled annotations on Connect
// handlers, and on plain HTTP routes through HTTP.
//
// Each request: an unknown procedure is denied. public passes with no
// caller. authenticated needs a caller. requires needs a caller, reads ids
// by field path, resolves parents, counts repeated ids once and asks the
// Authorizer for every check in one CheckBatch. Empty ids in a [] list are
// skipped. Any other empty id, or more than 1,000 checks, is InvalidArgument.
// A request that needs no check at all is denied. Any deny is
// PermissionDenied, and an Authorizer error or timeout denies with
// Unavailable. Streams are checked before the handler sees
// their first message and rechecked while open: a definite deny closes the
// stream with PermissionDenied, and a recheck that fails twice in a row
// closes it with Unavailable. In shadow mode every check runs and is
// logged, and every request is allowed.
//
// Long-lived state: the decision cache holds at most 10,000 decisions,
// dropping all of them when full, and forgets a
// tenant's older decisions once a response carries a newer revision. Each
// open stream has one recheck goroutine, stopped when its handler returns.
// The purge queue holds at most 1,000 resources and drops new ones when full.
type Interceptor struct {
	mode    Mode
	methods map[string]*method
	kinds   map[string]*latchkeyv1.Kind
	az      Authorizer
	caller  CallerFunc
	opts    interceptorOptions
	cache   *decisionCache // nil when the TTL is zero
	purges  chan purge     // nil without a Purger
	logger  func() *slog.Logger
	sleep   func(context.Context, time.Duration) bool

	rechecks atomic.Int64 // open streams being rechecked
}

var _ connect.Interceptor = (*Interceptor)(nil)

// Interceptor builds the interceptor for mode. In off mode it passes
// everything and needs no Authorizer or CallerFunc. It refuses a nil
// Authorizer or CallerFunc otherwise, a resolve_parent requirement with no
// resolver, and an option out of range.
func (r *Registration) Interceptor(mode Mode, az Authorizer, caller CallerFunc, opts ...InterceptorOption) (*Interceptor, error) {
	o := interceptorOptions{
		resolvers: map[string]ParentResolver{},
		timeout:   DefaultCheckTimeout,
		ttl:       DefaultDecisionCacheTTL,
		recheck:   DefaultRecheckInterval,
	}
	for _, opt := range opts {
		opt(&o)
	}
	var problems []string
	switch mode {
	case ModeOff:
	case ModeShadow, ModeRemote, ModeEmbedded:
		if az == nil {
			problems = append(problems, "no Authorizer")
		}
		if caller == nil {
			problems = append(problems, "no CallerFunc")
		}
	default:
		problems = append(problems, fmt.Sprintf("unknown mode %v", mode))
	}
	if o.timeout <= 0 {
		problems = append(problems, "the check timeout must be positive")
	}
	if o.ttl < 0 || o.ttl > MaxDecisionCacheTTL {
		problems = append(problems, fmt.Sprintf("the decision cache TTL must be between 0 and %v", MaxDecisionCacheTTL))
	}
	if o.recheck <= 0 || o.recheck > MaxRecheckInterval {
		problems = append(problems, fmt.Sprintf("the recheck interval must be positive and at most %v", MaxRecheckInterval))
	}
	for child, resolve := range o.resolvers {
		if resolve == nil {
			problems = append(problems, fmt.Sprintf("the parent resolver for %s is nil", child))
		}
	}
	for _, procedure := range r.Procedures() {
		for _, req := range r.methods[procedure].requirements {
			if req.resolveParent != "" && o.resolvers[req.resolveParent] == nil {
				problems = append(problems, fmt.Sprintf("%s: no parent resolver for %s", procedure, req.resolveParent))
			}
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("latchkey interceptor: %s", strings.Join(problems, "; "))
	}

	kinds := make(map[string]*latchkeyv1.Kind, len(r.push.GetKinds()))
	for _, k := range r.push.GetKinds() {
		kinds[k.GetName()] = k
	}
	ic := &Interceptor{
		mode: mode, methods: r.methods, kinds: kinds, az: az, caller: caller, opts: o,
		logger: r.logger, sleep: r.sleep,
	}
	if o.ttl > 0 && mode != ModeEmbedded {
		ic.cache = newDecisionCache(o.ttl, time.Now)
	}
	if o.purger != nil {
		ic.purges = make(chan purge, maxQueuedPurges)
	}
	return ic, nil
}

// check is one question for the Authorizer.
type check struct {
	kind   string
	action latchkeyv1.Action
	id     string // empty for read and create
}

// decision is a request the interceptor admitted: who asked and what was
// checked, for rechecks and purges.
type decision struct {
	tenant  string
	subject *latchkeyv1.Subject
	checks  []check
	purges  []check // deletes to purge once the handler succeeds
}

// authorize decides a Connect request. msg is nil before a client stream's
// first message, which is fine, since those methods check the tenant only.
func (ic *Interceptor) authorize(ctx context.Context, procedure string, msg protoreflect.Message) (d *decision, err error) {
	ctx, span := tel().span(ctx, "authorize", attribute.String("rpc.procedure", procedure))
	defer func() { endSpan(span, err) }()
	m, ok := ic.methods[procedure]
	if !ok {
		return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("latchkey: %s is not annotated", procedure))
	}
	return ic.decide(ctx, m.access, func(tenant string) ([]check, []check, error) {
		return ic.checksFor(ctx, tenant, m, msg)
	})
}

// decide admits a caller for access, then asks for the checks build makes.
// The decision it returns, as far as it got, is for the decision log even
// when it also returns an error.
func (ic *Interceptor) decide(ctx context.Context, a access, build func(tenant string) (checks, purges []check, err error)) (*decision, error) {
	if a == accessPublic {
		return &decision{}, nil
	}
	tenant, subject, err := ic.callerOf(ctx)
	if err != nil {
		return nil, err
	}
	d := &decision{tenant: tenant, subject: subject}
	if a == accessAuthenticated {
		return d, nil
	}
	if d.checks, d.purges, err = build(tenant); err != nil {
		return d, err
	}
	if len(d.checks) == 0 {
		return d, connect.NewError(connect.CodePermissionDenied, errors.New("latchkey: the request names nothing to check"))
	}
	return d, ic.ask(ctx, tenant, subject, d.checks, len(d.checks) == 1)
}

// callerOf is the request's tenant and subject, or Unauthenticated when
// there is no caller or the subject has no id or type.
func (ic *Interceptor) callerOf(ctx context.Context) (string, *latchkeyv1.Subject, error) {
	tenant, subject, ok := ic.caller(ctx)
	if !ok || tenant == "" || subject.GetId() == "" || subject.GetType() == latchkeyv1.SubjectType_SUBJECT_TYPE_UNSPECIFIED {
		return "", nil, connect.NewError(connect.CodeUnauthenticated, errors.New("latchkey: no caller"))
	}
	return tenant, subject, nil
}

// pending is one requirement and the id it reads, before its parent is
// resolved.
type pending struct {
	req *requirement
	id  string
}

// checksFor reads m's checks from msg: conditions, ids by field path and
// parents, each requirement and id once.
func (ic *Interceptor) checksFor(ctx context.Context, tenant string, m *method, msg protoreflect.Message) (checks, purges []check, err error) {
	todo, err := plan(m, msg)
	if err != nil {
		return nil, nil, err
	}
	return ic.resolveAll(ctx, tenant, todo)
}

// plan reads m's requirements from msg: conditions and ids by field path,
// each requirement and id once, without resolving any parent. It refuses more
// than maxChecks.
func plan(m *method, msg protoreflect.Message) ([]pending, error) {
	var todo []pending
	seen := map[pending]bool{}
	add := func(p pending) error {
		if seen[p] {
			return nil
		}
		seen[p] = true
		todo = append(todo, p)
		if len(todo) > maxChecks {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("latchkey: the request needs more than %d checks", maxChecks))
		}
		return nil
	}
	for i := range m.requirements {
		req := &m.requirements[i]
		if msg == nil && (req.id != nil || req.ifSet != nil || req.unlessSet != nil) {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("latchkey: the request has no message to check"))
		}
		if req.ifSet != nil && !req.ifSet.present(msg) || req.unlessSet != nil && req.unlessSet.present(msg) {
			continue
		}
		if req.id == nil {
			if err := add(pending{req: req}); err != nil {
				return nil, err
			}
			continue
		}
		for _, id := range req.id.values(msg) {
			if id == "" && req.id.listed() {
				continue // an unfinished list: the handler treats it as missing
			}
			if id == "" {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("latchkey: %s is empty", req.id.raw))
			}
			if err := add(pending{req: req, id: id}); err != nil {
				return nil, err
			}
		}
	}
	return todo, nil
}

// resolveAll turns planned requirements into checks, resolving each parent
// with the product's resolver, and lists the deletes to purge.
func (ic *Interceptor) resolveAll(ctx context.Context, tenant string, todo []pending) (checks, purges []check, err error) {
	for _, p := range todo {
		c := check{kind: p.req.kind, action: p.req.action, id: p.id}
		if p.req.resolveParent != "" {
			parent, err := ic.resolve(ctx, tenant, p.req.resolveParent, p.id)
			if err != nil || parent == "" {
				return nil, nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("latchkey: no parent for %s %q", p.req.resolveParent, p.id))
			}
			c.id = parent
		} else if c.action == latchkeyv1.Action_ACTION_DELETE && ic.kinds[c.kind].GetResourceScoped() {
			purges = append(purges, c)
		}
		checks = append(checks, c)
	}
	return checks, purges, nil
}

// resolve asks the product's resolver for child's parent.
func (ic *Interceptor) resolve(ctx context.Context, tenant, child, id string) (parent string, err error) {
	ctx, span := tel().span(ctx, "resolve_parent", attribute.String("latchkey.kind", child))
	defer func() { endSpan(span, err) }()
	return ic.opts.resolvers[child](ctx, tenant, id)
}

// ask puts checks to the Authorizer in one batch, through the cache when
// cached is set, and returns nil only when every one is allowed.
func (ic *Interceptor) ask(ctx context.Context, tenant string, subject *latchkeyv1.Subject, checks []check, cached bool) error {
	cached = cached && ic.cache != nil
	if cached {
		d, hit := ic.cache.get(tenant, subject, checks[0])
		tel().cacheLookups.Add(ctx, 1, metric.WithAttributes(attribute.Bool("hit", hit)))
		if hit {
			return denied(d.allowed, subject, checks[0], d.reason)
		}
	}
	resp, err := ic.askBatch(ctx, tenant, subject, checks)
	if err != nil {
		return err
	}
	results := resp.GetResults()
	if ic.cache != nil {
		ic.cache.seen(tenant, resp.GetRevision(), resp.GetInstanceRevision())
		// A missing tenant's deny is not cached: the tenant can be provisioned
		// at any moment, and no response the SDK has seen makes it stale.
		if cached && results[0].GetReason() != latchkeyv1.DenyReason_DENY_REASON_TENANT_NOT_PROVISIONED {
			ic.cache.put(tenant, subject, checks[0], results[0].GetAllowed(), results[0].GetReason(), resp.GetRevision(), resp.GetInstanceRevision())
		}
	}
	for i, r := range results {
		if err := denied(r.GetAllowed(), subject, checks[i], r.GetReason()); err != nil {
			return err
		}
	}
	return nil
}

// askBatch puts checks to the Authorizer in one batch and returns one result
// per check, or Unavailable when it could not be asked.
func (ic *Interceptor) askBatch(ctx context.Context, tenant string, subject *latchkeyv1.Subject, checks []check) (*latchkeyv1.CheckBatchResponse, error) {
	batch := &latchkeyv1.CheckBatchRequest{Checks: make([]*latchkeyv1.CheckRequest, len(checks))}
	for i, c := range checks {
		batch.Checks[i] = &latchkeyv1.CheckRequest{Tenant: tenant, Subject: subject, Kind: c.kind, Action: c.action, ResourceId: c.id}
	}
	resp, err := ic.checkBatch(ctx, batch)
	if err == nil && len(resp.Msg.GetResults()) != len(checks) {
		err = fmt.Errorf("%d results for %d checks", len(resp.Msg.GetResults()), len(checks))
	}
	if err != nil {
		// The cause stays in the log: it can name Latchkey's address.
		tel().unavailable.Add(ctx, 1)
		if ctx.Err() == nil { // not when the request itself ended
			ic.logger().WarnContext(ctx, "latchkey check failed", "error", err)
		}
		return nil, connect.NewError(connect.CodeUnavailable, errCheckFailed)
	}
	return resp.Msg, nil
}

// checkBatch calls the Authorizer under the check timeout. A panic or an
// empty answer is an error, since rechecks call it from their own goroutine.
func (ic *Interceptor) checkBatch(ctx context.Context, batch *latchkeyv1.CheckBatchRequest) (resp *connect.Response[latchkeyv1.CheckBatchResponse], err error) {
	ctx, span := tel().span(ctx, "check", attribute.Int("latchkey.checks", len(batch.GetChecks())))
	defer func() { endSpan(span, err) }()
	defer func() {
		if r := recover(); r != nil {
			resp, err = nil, fmt.Errorf("the Authorizer panicked: %v", r)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, ic.opts.timeout)
	defer cancel()
	start := time.Now()
	resp, err = ic.az.CheckBatch(ctx, connect.NewRequest(batch))
	tel().checkDuration.Record(ctx, time.Since(start).Seconds())
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		tel().checkTimeouts.Add(ctx, 1)
	}
	switch {
	case err != nil:
	case ctx.Err() != nil:
		// An answer after the deadline is not trusted, whatever it says.
		resp, err = nil, ctx.Err()
	case resp == nil || resp.Msg == nil:
		err = errors.New("the Authorizer answered nothing")
	}
	return resp, err
}

// endSpan ends a span, marking it failed when err is set.
func endSpan(span trace.Span, err error) {
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}

// errCheckFailed is what a caller sees when Latchkey could not be asked.
var errCheckFailed = errors.New("latchkey: authorization is unavailable")

// denied is nil when allowed, and PermissionDenied naming the check if not.
func denied(allowed bool, s *latchkeyv1.Subject, c check, reason latchkeyv1.DenyReason) error {
	if allowed {
		return nil
	}
	what := c.kind
	if c.id != "" {
		what += " " + c.id
	}
	msg := fmt.Sprintf("latchkey: %s may not %s %s", subjectString(s), actionName(c.action), what)
	if reason != latchkeyv1.DenyReason_DENY_REASON_UNSPECIFIED {
		msg += " (" + strings.ToLower(strings.TrimPrefix(reason.String(), "DENY_REASON_")) + ")"
	}
	return connect.NewError(connect.CodePermissionDenied, errors.New(msg))
}

func subjectString(s *latchkeyv1.Subject) string {
	switch s.GetType() {
	case latchkeyv1.SubjectType_SUBJECT_TYPE_USER:
		return "user:" + s.GetId()
	case latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE:
		return "service:" + s.GetId()
	}
	return s.GetId()
}

func actionName(a latchkeyv1.Action) string {
	return strings.ToLower(strings.TrimPrefix(a.String(), "ACTION_"))
}

// record logs a decision: every one in shadow mode, and denies in the
// modes that enforce.
func (ic *Interceptor) record(ctx context.Context, what string, d *decision, err error) {
	if err == nil && ic.mode != ModeShadow {
		return
	}
	attrs := []any{"mode", ic.mode.String(), "request", what, "allowed", err == nil}
	if d != nil && d.tenant != "" {
		attrs = append(attrs, "tenant", d.tenant, "subject", subjectString(d.subject))
	}
	if d != nil && len(d.checks) > 0 {
		names := make([]string, len(d.checks))
		for i, c := range d.checks {
			names[i] = c.kind + " " + actionName(c.action) + " " + c.id
		}
		attrs = append(attrs, "checks", strings.Join(names, ", "))
	}
	if err != nil {
		attrs = append(attrs, "code", connect.CodeOf(err).String(), "error", err.Error())
	}
	ic.logger().InfoContext(ctx, "latchkey decision", attrs...)
}

// WrapUnary checks a unary request before its handler runs, and queues
// purges after a delete succeeds.
func (ic *Interceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	if ic.mode == ModeOff {
		return next
	}
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if req.Spec().IsClient {
			return next(ctx, req)
		}
		var msg protoreflect.Message
		if m, ok := req.Any().(proto.Message); ok {
			msg = m.ProtoReflect()
		}
		procedure := req.Spec().Procedure
		d, err := ic.authorize(ctx, procedure, msg)
		ic.record(ctx, procedure, d, err)
		if err != nil && ic.mode.enforces() {
			return nil, err
		}
		resp, err := next(ctx, req)
		if err == nil && d != nil {
			// Shadow mode purges too: the handler deleted the resource
			// whether or not the check allowed it.
			ic.queuePurges(ctx, d.tenant, d.purges)
		}
		return resp, err
	}
}

// WrapStreamingClient leaves clients alone: the interceptor guards handlers.
func (ic *Interceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}
