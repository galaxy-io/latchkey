package latchkey

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// namePattern is a domain, or a kind's type after the dot, as the server
// checks them.
var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// access is which of the three method annotations a method carries.
type access int

const (
	accessRequires      access = iota + 1 // (latchkey.v1.requires)
	accessPublic                          // (latchkey.v1.public) = true
	accessAuthenticated                   // (latchkey.v1.authenticated) = true
)

// method is one RPC's compiled annotations, what the interceptor enforces.
// The interceptor must deny a request that yields no checks, because its
// conditions skip every requirement or a [] path names an empty list.
// Compiling already refuses requirements that can all be skipped, so only a
// list that is empty or holds only empty ids reaches that rule.
type method struct {
	procedure    string // /pkg.Service/Method
	desc         protoreflect.MethodDescriptor
	access       access
	requirements []requirement // set only for accessRequires, never empty there
}

// requirement is one compiled (latchkey.v1.requires).
type requirement struct {
	kind   string // the kind checked: the parent when resolveParent is set
	action latchkeyv1.Action
	// id is the path to the resource id. Nil for read and create, which are
	// checked at tenant scope.
	id *fieldPath
	// resolveParent is the child kind whose id id holds, a descendant of
	// kind at any depth. The interceptor asks the product's resolver for that
	// child for the id of kind, and checks that.
	resolveParent string
	// ifSet and unlessSet make the requirement apply only when the field is
	// set, or only when it is not, as protoreflect.Message.Has reports it.
	ifSet, unlessSet *fieldPath
}

// fieldPath is a checked path through a request message, such as
// graph.nodes[].connection_id.
type fieldPath struct {
	raw   string
	steps []pathStep
}

// pathStep is one field on a path. each means the field is repeated and the
// path continues into every element ([] in the path).
type pathStep struct {
	field protoreflect.FieldDescriptor
	each  bool
}

// compiler reads annotations and collects every problem it finds.
type compiler struct {
	domain   string
	kinds    map[string]*latchkeyv1.Kind // by name, cloned out of the options
	refused  map[string]bool             // kinds already reported, so requirements naming them add no noise
	methods  map[string]*method
	problems []string

	display     *latchkeyv1.Domain // the first file's domain option, nil when no file sets one
	displayFrom string             // that file's path
}

func newCompiler(domain string) *compiler {
	return &compiler{domain: domain, kinds: map[string]*latchkeyv1.Kind{}, refused: map[string]bool{}, methods: map[string]*method{}}
}

// fail records a problem at a location: a service, a procedure, or "" for
// the registration as a whole.
func (c *compiler) fail(at, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if at != "" {
		msg = at + ": " + msg
	}
	c.problems = append(c.problems, msg)
}

func (c *compiler) err() error {
	if len(c.problems) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %s", errProblems, strings.Join(c.problems, "; "))
}

// compile reads kinds from every service first, so a requirement may name a
// kind another service declares, then compiles every method.
func (c *compiler) compile(services []protoreflect.ServiceDescriptor) {
	unique := make([]protoreflect.ServiceDescriptor, 0, len(services))
	seen := map[protoreflect.FullName]protoreflect.ServiceDescriptor{}
	for i, s := range services {
		if s == nil {
			c.fail("", "service %d is nil", i)
			continue
		}
		// A service passed twice compiles once, so its problems are
		// reported once. Generated descriptors are one shared value per
		// process, so a second, different descriptor under the same name is
		// another copy of the proto, perhaps an older one. Skipping it could
		// leave its methods unchecked, so it is refused, even when it looks
		// identical.
		prev, dup := seen[s.FullName()]
		switch {
		case !dup:
			seen[s.FullName()] = s
			unique = append(unique, s)
		case prev != s:
			c.fail("", "two different descriptors of service %s were passed", s.FullName())
		}
	}
	files := map[protoreflect.FileDescriptor]bool{}
	for _, s := range unique {
		if f := s.ParentFile(); f != nil && !files[f] {
			files[f] = true
			if c.checkNewOptions(f.Path(), f.Options()) {
				c.readDomain(f)
			}
		}
		c.checkNewOptions(string(s.FullName()), s.Options())
		c.readKinds(s)
	}
	c.checkParents()
	for _, s := range unique {
		var first string
		if ks := serviceKinds(s); len(ks) > 0 {
			first = c.qualify(ks[0].GetName())
		}
		methods := s.Methods()
		for i := range methods.Len() {
			c.compileMethod(s, methods.Get(i), first)
		}
	}
}

func serviceKinds(s protoreflect.ServiceDescriptor) []*latchkeyv1.Kind {
	opts := s.Options()
	if opts == nil {
		return nil
	}
	ks, _ := proto.GetExtension(opts, latchkeyv1.E_Kind).([]*latchkeyv1.Kind)
	return ks
}

// qualify adds the domain to a kind's type as an annotation names it, so
// every step after reading annotations sees full names. A bad type yields a
// name no valid kind has, which still keys refused.
func (c *compiler) qualify(typ string) string {
	return c.domain + "." + typ
}

// checkType reports whether an annotation names a kind by its type alone,
// recording why when it does not. field says which annotation field.
func (c *compiler) checkType(at, field, typ string) bool {
	if i := strings.LastIndex(typ, "."); i >= 0 {
		c.fail(at, "%s %q includes a domain, so write its type, %q (Latchkey adds %s.)", field, typ, typ[i+1:], c.domain)
		return false
	}
	if !namePattern.MatchString(typ) {
		c.fail(at, "%s %q is not a lowercase type, such as %q", field, typ, "pipeline")
		return false
	}
	return true
}

// readType adds the domain to a type a requirement names. bad reports a type
// checkType refuses, even when a kind declared under it was refused too, so
// every annotation that needs a fix is reported.
func (c *compiler) readType(at, field, typ string) (name string, bad bool) {
	return c.qualify(typ), !c.checkType(at, field, typ)
}

// readKinds checks a service's kinds and adds them under their full names.
// The options belong to the descriptor, shared by the whole process, so
// kinds are cloned before anything touches them.
func (c *compiler) readKinds(s protoreflect.ServiceDescriptor) {
	at := string(s.FullName())
	for _, k := range serviceKinds(s) {
		k = proto.Clone(k).(*latchkeyv1.Kind)
		k.Actions = sortedActions(k.GetActions())
		name := c.qualify(k.GetName())
		if unknown(k) {
			c.fail(at, "kind %q has fields this SDK does not know, so upgrade the SDK", name)
			c.refused[name] = true
			continue
		}
		if !c.checkType(at, "kind", k.GetName()) {
			c.refused[name] = true
			continue
		}
		k.Name = name
		bad := false
		if len(k.GetActions()) == 0 {
			c.fail(at, "kind %s has no actions", name)
			bad = true
		}
		for _, a := range k.GetActions() {
			if !validAction(a) {
				c.fail(at, "kind %s has action %v, which is not in the vocabulary", name, a)
				bad = true
			}
		}
		if !validDisplayName(k.GetDisplayName()) {
			c.fail(at, "kind %s display name %q has blank edges, invisible characters or more than %d characters", name, k.GetDisplayName(), maxDisplayName)
			bad = true
		}
		if k.GetRetired() {
			c.fail(at, "kind %s sets retired, which is output only (retire it with WithRetiredKinds)", name)
			bad = true
		}
		if p := k.GetParentKind(); p != "" {
			switch {
			case !c.checkType(at, "parent kind", p):
				bad = true
			case c.qualify(p) == name:
				c.fail(at, "kind %s is its own parent", name)
				bad = true
			default:
				p = c.qualify(p)
				k.ParentKind = p
			}
			if k.GetResourceScoped() {
				c.fail(at, "child kind %s cannot be resource scoped, since it is controlled through %s", name, p)
				bad = true
			}
		}
		if bad {
			c.refused[name] = true
			continue
		}
		if prev, dup := c.kinds[name]; dup {
			if !proto.Equal(prev, k) {
				c.fail(at, "kind %s is declared again with different attributes", name)
			}
			continue
		}
		c.kinds[name] = k
	}
}

// checkParents refuses a parent kind no service declares, and parent loops.
func (c *compiler) checkParents() {
	for _, name := range slices.Sorted(maps.Keys(c.kinds)) {
		seen := map[string]bool{name: true}
		for parent := c.kinds[name].GetParentKind(); parent != "" && !c.refused[parent]; {
			p, ok := c.kinds[parent]
			if !ok {
				c.fail("", "kind %s has parent %s, which no service declares", name, parent)
				break
			}
			if seen[parent] {
				c.fail("", "kind %s has a parent loop", name)
				break
			}
			seen[parent] = true
			parent = p.GetParentKind()
		}
	}
}

func (c *compiler) compileMethod(s protoreflect.ServiceDescriptor, md protoreflect.MethodDescriptor, firstKind string) {
	procedure := "/" + string(s.FullName()) + "/" + string(md.Name())
	m := &method{procedure: procedure, desc: md}
	var reqs []*latchkeyv1.Requirement
	var public, authenticated bool
	if !c.checkNewOptions(procedure, md.Options()) {
		return
	}
	if opts := md.Options(); opts != nil {
		reqs, _ = proto.GetExtension(opts, latchkeyv1.E_Requires).([]*latchkeyv1.Requirement)
		public, _ = proto.GetExtension(opts, latchkeyv1.E_Public).(bool)
		authenticated, _ = proto.GetExtension(opts, latchkeyv1.E_Authenticated).(bool)
	}
	var count int
	if len(reqs) > 0 {
		count++
		m.access = accessRequires
	}
	if public {
		count++
		m.access = accessPublic
	}
	if authenticated {
		count++
		m.access = accessAuthenticated
	}
	switch count {
	case 0:
		c.fail(procedure, "has none of requires, public or authenticated")
		return
	case 1:
	default:
		c.fail(procedure, "has more than one of requires, public and authenticated")
		return
	}
	in := md.Input()
	for i, r := range reqs {
		at := procedure
		if len(reqs) > 1 {
			at = fmt.Sprintf("%s requirement %d", procedure, i+1)
		}
		if req, ok := c.compileRequirement(at, r, in, firstKind); ok {
			m.requirements = append(m.requirements, req)
		}
	}
	if m.access == accessRequires && len(m.requirements) == len(reqs) {
		c.checkCoverage(procedure, md, m.requirements)
	}
	c.methods[procedure] = m
}

// checkCoverage refuses requirements a request could skip entirely, and
// request-derived checks on client streams.
//
// Every requirement but one pair can be conditional: if_set and unless_set
// on the same field always leave exactly one in force. Otherwise a request
// could meet no requirement and reach the handler unchecked.
//
// The interceptor checks a client stream on its first message, so ids and
// conditions read from that message say nothing about the messages after
// it. Only tenant checks fit a client stream.
func (c *compiler) checkCoverage(procedure string, md protoreflect.MethodDescriptor, reqs []requirement) {
	always := false
	ifSet, unlessSet := map[string]bool{}, map[string]bool{}
	for _, r := range reqs {
		switch {
		case r.ifSet != nil:
			ifSet[r.ifSet.raw] = true
		case r.unlessSet != nil:
			unlessSet[r.unlessSet.raw] = true
		default:
			always = true
		}
	}
	covered := always
	for p := range ifSet {
		covered = covered || unlessSet[p]
	}
	if !covered {
		c.fail(procedure, "every requirement is conditional, so a request could meet none (add one that always applies, or pair if_set and unless_set on one field)")
	}
	if md.IsStreamingClient() && slices.ContainsFunc(reqs, func(r requirement) bool {
		return r.id != nil || r.ifSet != nil || r.unlessSet != nil
	}) {
		c.fail(procedure, "is client streaming, so only its first message would be checked, and it can take no id_field, if_set or unless_set")
	}
}

// tenantScoped are the actions checked on the tenant, never one resource.
func tenantScoped(a latchkeyv1.Action) bool {
	return a == latchkeyv1.Action_ACTION_READ || a == latchkeyv1.Action_ACTION_CREATE
}

func (c *compiler) compileRequirement(at string, r *latchkeyv1.Requirement, in protoreflect.MessageDescriptor, firstKind string) (requirement, bool) {
	start := len(c.problems)
	if unknown(r) {
		c.fail(at, "has fields this SDK does not know, so upgrade the SDK")
		return requirement{}, false
	}
	req := requirement{kind: firstKind, action: r.GetAction()}
	var badKind, badParent bool
	if typ := r.GetKind(); typ != "" {
		req.kind, badKind = c.readType(at, "requirement kind", typ)
	} else if firstKind == "" {
		c.fail(at, "names no kind, and its service declares none to default to")
	}
	if typ := r.GetResolveParent(); typ != "" {
		req.resolveParent, badParent = c.readType(at, "resolve_parent", typ)
	}
	k, declared := c.kinds[req.kind]
	switch {
	case !validAction(req.action):
		c.fail(at, "action %v is not in the vocabulary", req.action)
	case badKind, c.refused[req.kind]:
		// Reported above, or with the kind.
	case req.kind != "" && !declared:
		c.fail(at, "names kind %s, which no service declares", req.kind)
	case declared && !slices.Contains(k.GetActions(), req.action):
		c.fail(at, "needs %v, which kind %s does not support", req.action, req.kind)
	case declared && k.GetParentKind() != "" && !tenantScoped(req.action):
		// A child kind cannot hold resource bindings, so a direct check could
		// only see tenant grants and would deny every binding above it. The
		// hint keeps the kind the id belongs to: the requirement's own
		// resolve_parent when that sits under the same top, or else its kind.
		root, idKind := c.root(req.kind), req.kind
		if c.descends(req.resolveParent, root) {
			idKind = req.resolveParent
		}
		// The hint is for an annotation, so it names types.
		c.fail(at, "checks %v on child kind %s directly (check %s with resolve_parent: %s instead)",
			req.action, req.kind, strings.TrimPrefix(root, c.domain+"."), strings.TrimPrefix(idKind, c.domain+"."))
	}

	idField := r.GetIdField()
	if validAction(req.action) {
		switch {
		case tenantScoped(req.action) && idField != "":
			c.fail(at, "%v is checked on the tenant, so it takes no id_field", req.action)
		case !tenantScoped(req.action) && idField == "":
			c.fail(at, "%v is checked on one resource, so it needs an id_field", req.action)
		}
	}
	if idField != "" {
		req.id = c.path(at, "id_field", in, idField, true)
	}

	if child := req.resolveParent; child != "" {
		switch _, ok := c.kinds[child]; {
		case badParent, c.refused[child]:
			// Reported above, or with the kind.
		case !ok:
			c.fail(at, "resolve_parent names kind %s, which no service declares", child)
		case !c.descends(child, req.kind):
			c.fail(at, "resolve_parent kind %s does not descend from the checked kind %s", child, req.kind)
		}
		if tenantScoped(req.action) {
			c.fail(at, "%v is checked on the tenant, so resolve_parent does not apply", req.action)
		}
	}

	if r.GetIfSet() != "" && r.GetUnlessSet() != "" {
		c.fail(at, "sets both if_set and unless_set")
	}
	if p := r.GetIfSet(); p != "" {
		req.ifSet = c.path(at, "if_set", in, p, false)
	}
	if p := r.GetUnlessSet(); p != "" {
		req.unlessSet = c.path(at, "unless_set", in, p, false)
	}
	return req, len(c.problems) == start
}

// path checks a field path against the request message. An id path ends in
// a string, and may use [] on repeated message or string fields to expand to
// one id per element. A presence path (if_set, unless_set) takes no [], since
// presence of one element among many has no single answer.
func (c *compiler) path(at, option string, msg protoreflect.MessageDescriptor, raw string, id bool) *fieldPath {
	p := &fieldPath{raw: raw}
	parts := strings.Split(raw, ".")
	for i, part := range parts {
		last := i == len(parts)-1
		name, each := strings.CutSuffix(part, "[]")
		if msg == nil {
			c.fail(at, "%s %q: %s is not a message, so it has no field %s", option, raw, parts[i-1], name)
			return nil
		}
		fd := msg.Fields().ByName(protoreflect.Name(name))
		if fd == nil {
			c.fail(at, "%s %q: %s has no field %s", option, raw, msg.FullName(), name)
			return nil
		}
		switch {
		case each && !id:
			c.fail(at, "%s %q: [] is only for id_field", option, raw)
			return nil
		case each && (fd.Cardinality() != protoreflect.Repeated || fd.IsMap()):
			c.fail(at, "%s %q: [] on %s, which is not a list", option, raw, name)
			return nil
		case each:
		case fd.IsMap() && (id || !last):
			c.fail(at, "%s %q: %s is a map, which a path cannot enter", option, raw, name)
			return nil
		case fd.Cardinality() == protoreflect.Repeated && id:
			c.fail(at, "%s %q: %s is repeated, so it needs []", option, raw, name)
			return nil
		case fd.Cardinality() == protoreflect.Repeated && !last:
			c.fail(at, "%s %q: %s is repeated, which %s cannot enter", option, raw, name, option)
			return nil
		}
		p.steps = append(p.steps, pathStep{field: fd, each: each})
		msg = fd.Message()
		if last && id && fd.Kind() != protoreflect.StringKind {
			c.fail(at, "%s %q: %s is %v, not a string", option, raw, name, fd.Kind())
			return nil
		}
	}
	return p
}

// checkRetired checks the retire options against the domain and its kinds.
// A kind declared and retired at once would be pushed and taken back in one
// push, which the server refuses too.
func (c *compiler) checkRetired(o options) {
	for _, name := range o.retiredKinds {
		if !c.ownKind(name) {
			c.fail("", "retired kind %q is not %s.<type>", name, c.domain)
		} else if _, ok := c.kinds[name]; ok {
			c.fail("", "kind %s is both declared and retired", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(o.retiredActions)) {
		if slices.Contains(o.retiredKinds, name) {
			// The server retires actions before kinds, and refuses retiring a
			// kind's last action, so the pair could fail every push.
			c.fail("", "kind %s is given to both WithRetiredKinds and WithRetiredActions (retiring the kind is enough)", name)
			continue
		}
		if !c.ownKind(name) {
			c.fail("", "retired actions name kind %q, which is not %s.<type>", name, c.domain)
			continue
		}
		if len(o.retiredActions[name]) == 0 {
			c.fail("", "kind %s is given to WithRetiredActions with no actions", name)
		}
		for _, a := range o.retiredActions[name] {
			if !validAction(a) {
				c.fail("", "kind %s retires action %v, which is not in the vocabulary", name, a)
			} else if k, ok := c.kinds[name]; ok && slices.Contains(k.GetActions(), a) {
				c.fail("", "kind %s both declares and retires %v", name, a)
			}
		}
	}
}

// root is the top of name's parent chain: the kind a resource check on any
// kind in the chain runs on. Loops were reported by checkParents, and stop
// the walk here.
func (c *compiler) root(name string) string {
	seen := map[string]bool{}
	for !seen[name] {
		seen[name] = true
		parent := c.kinds[name].GetParentKind()
		if _, ok := c.kinds[parent]; !ok {
			return name
		}
		name = parent
	}
	return name
}

// descends reports whether ancestor is above child in its parent chain, at
// any depth.
func (c *compiler) descends(child, ancestor string) bool {
	seen := map[string]bool{child: true}
	for p := c.kinds[child].GetParentKind(); p != "" && !seen[p]; p = c.kinds[p].GetParentKind() {
		if p == ancestor {
			return true
		}
		seen[p] = true
	}
	return false
}

func (c *compiler) ownKind(name string) bool {
	typ, ok := strings.CutPrefix(name, c.domain+".")
	return ok && namePattern.MatchString(typ)
}

// Latchkey's options use field numbers firstOption to lastOption, those it
// has now and those to come (options.proto).
const firstOption, lastOption = 50001, 50099

// checkNewOptions refuses options carrying a Latchkey option this SDK has
// no type for, as when the product's protos were built against a newer
// options.proto. Its generated code leaves such an option undecoded, so it
// would otherwise be dropped, and it could narrow access. It reports whether
// opts is clean.
func (c *compiler) checkNewOptions(at string, opts proto.Message) bool {
	if opts == nil {
		return true
	}
	b := opts.ProtoReflect().GetUnknown()
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			c.fail(at, "has options this SDK cannot read, so upgrade the SDK")
			return false
		}
		m := protowire.ConsumeFieldValue(num, typ, b[n:])
		if m < 0 {
			c.fail(at, "has options this SDK cannot read, so upgrade the SDK")
			return false
		}
		if num >= firstOption && num <= lastOption {
			c.fail(at, "has Latchkey option %d, which this SDK does not know, so upgrade the SDK", num)
			return false
		}
		b = b[n+m:]
	}
	return true
}

// unknown reports whether an annotation carries fields this SDK's
// generated code does not know, as when the product's protos were built
// against a newer options.proto. A field the SDK cannot see could narrow
// access, so it is refused rather than dropped.
func unknown(m proto.Message) bool {
	return len(m.ProtoReflect().GetUnknown()) > 0
}

// validAction reports whether a is one of the six shared actions.
func validAction(a latchkeyv1.Action) bool {
	_, named := latchkeyv1.Action_name[int32(a)]
	return named && a != latchkeyv1.Action_ACTION_UNSPECIFIED
}

// sortedActions sorts and deduplicates, so the push is the same however the
// product ordered its annotations.
func sortedActions(as []latchkeyv1.Action) []latchkeyv1.Action {
	as = slices.Clone(as)
	slices.Sort(as)
	return slices.Compact(as)
}
