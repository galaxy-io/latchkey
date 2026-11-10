package engine

import (
	"fmt"
	"sort"
)

// EffectiveBinding is a binding that reaches a subject, directly or through
// a group.
type EffectiveBinding struct {
	Binding  Binding
	Role     Role
	ViaGroup string
}

// Explanation is a subject's effective access in one tenant, what
// ExplainAccess and `latchkey explain` report.
type Explanation struct {
	// Known is false when the id matches no subject in the tenant, the
	// usual cause of a surprising deny.
	Known    bool
	Active   bool
	Groups   []string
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
	for id := range members.groups {
		e.Groups = append(e.Groups, tenant.Groups[id].Name)
	}
	sort.Strings(e.Groups)
	for _, b := range tenant.Bindings {
		if !members.has(b) {
			continue
		}
		role, _ := tenant.role(b.RoleID)
		eb := EffectiveBinding{Binding: b, Role: role}
		if b.MemberType == MemberGroup {
			eb.ViaGroup = tenant.Groups[b.MemberID].Name
		}
		e.Bindings = append(e.Bindings, eb)
	}
	return e, nil
}
