package engine

import (
	"errors"
	"fmt"
	"slices"
)

// Errors mean a misconfigured product, not a denied caller. The interceptor
// treats them as a deny but counts them separately.
var (
	ErrTenantNotProvisioned = errors.New("tenant not provisioned")
	ErrUnknownKind          = errors.New("unknown kind")
	ErrKindRetired          = errors.New("kind retired")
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
// the exact kind and action, at a scope that covers the resource, allows.
func (s *Snapshot) Check(req Request) (Decision, error) {
	tenant, kind, err := s.validate(req)
	if err != nil {
		return Decision{}, err
	}
	d := Decision{Revision: tenant.Revision, InstanceRevision: s.InstanceRevision}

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

func (s *Snapshot) validate(req Request) (*Tenant, Kind, error) {
	tenant, ok := s.Tenants[req.Tenant]
	if !ok {
		return nil, Kind{}, fmt.Errorf("%w: %s", ErrTenantNotProvisioned, req.Tenant)
	}
	kind, ok := s.Kinds[req.Kind]
	switch {
	case !ok:
		return nil, Kind{}, fmt.Errorf("%w: %s", ErrUnknownKind, req.Kind)
	case kind.Retired:
		return nil, Kind{}, fmt.Errorf("%w: %s", ErrKindRetired, req.Kind)
	case !req.Action.Valid() || !kind.Supports(req.Action):
		return nil, Kind{}, fmt.Errorf("%w: %s %s", ErrActionNotSupported, req.Kind, req.Action)
	case !req.Action.TenantOnly() && req.ResourceID == "":
		return nil, Kind{}, fmt.Errorf("%w: %s %s", ErrMissingResourceID, req.Kind, req.Action)
	}
	return tenant, kind, nil
}

// grants reports whether binding b's role holds action on kind. A
// resource-scoped binding applies only its role's permissions for its own
// kind, which the caller has already matched.
func (t *Tenant) grants(b Binding, kind Kind, action Action) bool {
	role, ok := t.role(b.RoleID)
	return ok && role.holds(kind, action)
}

// IsAdmin reports whether subject holds Admin across tenantID, directly or
// through a group. As in Check, an unknown service and an inactive subject
// hold nothing, and a user not yet saved is treated as active.
func (s *Snapshot) IsAdmin(tenantID string, subject Subject) bool {
	if !s.IsActive(tenantID, subject) {
		return false
	}
	tenant := s.Tenants[tenantID]
	members := tenant.membersOf(subject)
	return slices.ContainsFunc(tenant.Bindings, func(b Binding) bool {
		return b.RoleID == AdminRoleID && b.TenantScoped() && members.has(b)
	})
}

// IsActive reports whether subject may act in tenantID at all: it is a
// known, active subject of the tenant, or a user not yet saved, which Check
// treats as active. An unknown service and an inactive subject are not.
func (s *Snapshot) IsActive(tenantID string, subject Subject) bool {
	tenant, ok := s.Tenants[tenantID]
	if !ok {
		return false
	}
	record, known := tenant.Subjects[subject]
	if !known {
		return subject.Type == User
	}
	return record.Active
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
		if all, ok := t.AllMembers(); ok {
			m.groups[all.ID] = true
		}
	}
	return m
}
