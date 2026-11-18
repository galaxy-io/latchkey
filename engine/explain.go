package engine

import (
	"fmt"
	"maps"
	"slices"
)

// EffectiveBinding is a binding that reaches a subject, directly or through
// a group.
type EffectiveBinding struct {
	Binding Binding
	Role    Role
	// ViaGroupID is set when the binding reaches the subject through a group.
	ViaGroupID string
}

// Explanation is a subject's effective access in one tenant, what
// ExplainAccess and `latchkey explain` report.
type Explanation struct {
	// Known is false when the id matches no subject in the tenant, the
	// usual cause of a surprising deny.
	Known  bool
	Active bool
	// GroupIDs lists every group the subject is in, All members included.
	// Names are resolved where the explanation is shown.
	GroupIDs []string
	Bindings []EffectiveBinding
	Revision uint64
	// InstanceRevision is the snapshot's domain and kind revision.
	InstanceRevision uint64
}

// Explain lists every binding that reaches subject in tenant.
func (s *Snapshot) Explain(tenantID string, subject Subject) (Explanation, error) {
	tenant, ok := s.Tenants[tenantID]
	if !ok {
		return Explanation{}, fmt.Errorf("%w: %s", ErrTenantNotProvisioned, tenantID)
	}
	rec, known := tenant.Subjects[subject]
	e := Explanation{
		Known:            known,
		Active:           rec.Active,
		Revision:         tenant.Revision,
		InstanceRevision: s.InstanceRevision,
	}
	members := tenant.membersOf(subject)
	e.GroupIDs = slices.Sorted(maps.Keys(members.groups))
	for _, b := range tenant.Bindings {
		if !members.has(b) {
			continue
		}
		role, _ := tenant.role(b.RoleID)
		eb := EffectiveBinding{Binding: b, Role: role}
		if b.MemberType == MemberGroup {
			eb.ViaGroupID = b.MemberID
		}
		e.Bindings = append(e.Bindings, eb)
	}
	return e, nil
}

// IsAdmin reports whether subject is a known, active subject of tenant that
// holds Admin at tenant scope, directly or through a group. An unseen user
// is never an Admin, even where All members holds Admin.
func (s *Snapshot) IsAdmin(tenantID string, subject Subject) bool {
	tenant, ok := s.Tenants[tenantID]
	if !ok {
		return false
	}
	if rec, known := tenant.Subjects[subject]; !known || !rec.Active {
		return false
	}
	members := tenant.membersOf(subject)
	for _, b := range tenant.Bindings {
		if b.RoleID == AdminRoleID && b.TenantScoped() && members.has(b) {
			return true
		}
	}
	return false
}

// Admits reports whether a check would evaluate subject in tenant rather
// than deny it outright: a known, active subject, or an unseen user, whom a
// check treats as both. An inactive subject, an unknown service and a tenant
// the snapshot lacks are not admitted.
func (s *Snapshot) Admits(tenantID string, subject Subject) bool {
	tenant, ok := s.Tenants[tenantID]
	if !ok {
		return false
	}
	rec, known := tenant.Subjects[subject]
	if !known {
		return subject.Type == User
	}
	return rec.Active
}
