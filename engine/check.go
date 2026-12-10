package engine

import (
	"errors"
	"fmt"
)

// Errors mean a check that names something no snapshot could answer, a bug
// in the product that asked. A missing tenant or a retired kind is a deny,
// not an error.
var (
	// ErrTenantNotProvisioned is Explain's, for a tenant it cannot find.
	ErrTenantNotProvisioned = errors.New("tenant not provisioned")
	ErrUnknownKind          = errors.New("unknown kind")
	ErrActionNotSupported   = errors.New("kind does not support action")
	ErrMissingResourceID    = errors.New("resource id required")
)

// DenyReason says why a check denied.
type DenyReason int

// Deny reasons. NotDenied is the zero value, carried by an allow. The values
// match the proto's DenyReason numbers, so the server can convert directly.
const (
	NotDenied DenyReason = iota
	NoBinding
	SubjectUnknown
	SubjectInactive
	// RevisionTimeout means a min_revision wait timed out. The server sets it;
	// Check never does.
	RevisionTimeout
	// ImpersonationNotAllowed means a check with an actor asked for more than
	// impersonation allows. Until impersonation is designed, that is anything
	// but read.
	ImpersonationNotAllowed
	// TenantNotProvisioned means the snapshot holds no such tenant.
	TenantNotProvisioned
	// KindRetired means the kind is retired, which grants nothing to anyone.
	KindRetired
)

// String is the reason as shown in logs and explanations.
func (r DenyReason) String() string {
	switch r {
	case NoBinding:
		return "no binding"
	case SubjectUnknown:
		return "unknown subject"
	case SubjectInactive:
		return "inactive subject"
	case RevisionTimeout:
		return "revision timeout"
	case ImpersonationNotAllowed:
		return "not allowed while impersonating"
	case TenantNotProvisioned:
		return "tenant not provisioned"
	case KindRetired:
		return "kind retired"
	}
	return ""
}

// Request is one check.
type Request struct {
	Tenant  string
	Subject Subject
	Kind    string
	Action  Action
	// ResourceID is required for update, delete, invoke and use, and ignored
	// for read and create.
	ResourceID string
	// Actor is set when staff act as the subject.
	Actor *Subject
}

// Decision is a check's answer. Every decision carries the revision it was
// made at, and an allow names the binding that granted it.
type Decision struct {
	Allowed   bool
	Revision  uint64
	BindingID string
	Reason    DenyReason
	// InstanceRevision is the snapshot's domain and kind revision.
	InstanceRevision uint64
	// JustInTime is set when the subject was an unseen user of the tenant,
	// treated as known and active. The caller saves it in the background,
	// with no revision bump.
	JustInTime bool
}

// Check answers whether req.Subject may perform req.Action on req.Kind, and
// on req.ResourceID. Deny is the default: only a binding whose role holds
// the exact kind and action, at a scope that covers the resource, allows. A
// tenant the snapshot does not hold, and then a retired kind, deny before
// any subject or binding is read. Only a check no snapshot could answer is
// an error.
func (s *Snapshot) Check(req Request) (Decision, error) {
	kind, err := s.validate(req)
	if err != nil {
		return Decision{}, err
	}
	d := Decision{InstanceRevision: s.InstanceRevision}
	tenant, ok := s.Tenants[req.Tenant]
	if !ok {
		d.Reason = TenantNotProvisioned
		return d, nil
	}
	d.Revision = tenant.Revision
	if kind.Retired {
		d.Reason = KindRetired
		return d, nil
	}

	subject, known := tenant.Subjects[req.Subject]
	switch {
	case !known && req.Subject.Type == User:
		subject = SubjectRecord{Subject: req.Subject, Active: true}
		d.JustInTime = true
	case !known:
		d.Reason = SubjectUnknown
		return d, nil
	case !subject.Active:
		d.Reason = SubjectInactive
		return d, nil
	}

	if req.Actor != nil && req.Action != Read {
		d.Reason = ImpersonationNotAllowed
		return d, nil
	}

	members := tenant.membersOf(subject.Subject)
	// Tenant-scoped bindings first, then the resource's own, as the design
	// orders them, so the reported binding is stable.
	for _, b := range tenant.Bindings {
		if b.TenantScoped() && members.has(b) && tenant.grants(b, kind, req.Action) {
			d.Allowed, d.BindingID = true, b.ID
			return d, nil
		}
	}
	if !req.Action.TenantOnly() {
		for _, b := range tenant.Bindings {
			if b.Kind == kind.Name && b.ResourceID == req.ResourceID &&
				members.has(b) && tenant.grants(b, kind, req.Action) {
				d.Allowed, d.BindingID = true, b.ID
				return d, nil
			}
		}
	}
	d.Reason = NoBinding
	return d, nil
}

// CheckAll evaluates several requirements against one snapshot, as
// CheckBatch does for an RPC with several requires. allowed is true only
// when every decision allows.
func (s *Snapshot) CheckAll(reqs []Request) (decisions []Decision, allowed bool, err error) {
	decisions = make([]Decision, 0, len(reqs))
	allowed = len(reqs) > 0
	for _, r := range reqs {
		d, err := s.Check(r)
		if err != nil {
			return nil, false, err
		}
		decisions = append(decisions, d)
		allowed = allowed && d.Allowed
	}
	return decisions, allowed, nil
}

// validate is req's kind, or why no snapshot could answer req. It reads no
// tenant, so a bad check is an error in a missing tenant too.
func (s *Snapshot) validate(req Request) (Kind, error) {
	kind, ok := s.Kinds[req.Kind]
	switch {
	case !ok:
		return Kind{}, fmt.Errorf("%w: %s", ErrUnknownKind, req.Kind)
	case !req.Action.Valid() || !kind.Supports(req.Action):
		return Kind{}, fmt.Errorf("%w: %s %s", ErrActionNotSupported, req.Kind, req.Action)
	case !req.Action.TenantOnly() && req.ResourceID == "":
		return Kind{}, fmt.Errorf("%w: %s %s", ErrMissingResourceID, req.Kind, req.Action)
	}
	return kind, nil
}

// grants reports whether binding b's role holds action on kind. A
// resource-scoped binding applies only its role's permissions for its own
// kind, which the caller has already matched.
func (t *Tenant) grants(b Binding, kind Kind, action Action) bool {
	role, ok := t.role(b.RoleID)
	return ok && role.holds(kind, action)
}

// memberSet is a subject plus every group it belongs to.
type memberSet struct {
	subject Subject
	groups  map[string]bool
}

func (m memberSet) has(b Binding) bool {
	switch b.MemberType {
	case MemberGroup:
		return m.groups[b.MemberID]
	case MemberUser:
		return m.subject.Type == User && m.subject.ID == b.MemberID
	case MemberService:
		return m.subject.Type == Service && m.subject.ID == b.MemberID
	}
	return false
}

// membersOf resolves a subject's groups. Users are always in Everyone;
// services never are.
func (t *Tenant) membersOf(s Subject) memberSet {
	m := memberSet{subject: s, groups: map[string]bool{}}
	for _, id := range t.Memberships[s] {
		m.groups[id] = true
	}
	if s.Type == User {
		if all, ok := t.Everyone(); ok {
			m.groups[all.ID] = true
		}
	}
	return m
}
