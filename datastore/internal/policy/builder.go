// Package policy turns datastore rows into the engine's types. Both
// backends read the same tables, so they share one builder and agree on
// every rule, such as leaving out rows of tenants that are not provisioned.
package policy

import (
	"strings"

	"github.com/galaxy-io/latchkey/engine"
)

// Builder collects one read's rows into tenants. Add tenants first; rows
// for a tenant that was not added are not provisioned and are dropped.
type Builder struct {
	Tenants map[string]*engine.Tenant
	// roleTenant finds a custom role's tenant when its permissions arrive.
	roleTenant map[string]*engine.Tenant
}

// NewBuilder returns an empty Builder.
func NewBuilder() *Builder {
	return &Builder{Tenants: map[string]*engine.Tenant{}, roleTenant: map[string]*engine.Tenant{}}
}

// Tenant adds a provisioned tenant at its access revision.
func (b *Builder) Tenant(id string, revision int64) {
	b.Tenants[id] = &engine.Tenant{
		ID:          id,
		Revision:    Revision(revision),
		Subjects:    map[engine.Subject]engine.SubjectRecord{},
		Groups:      map[string]engine.Group{},
		Memberships: map[engine.Subject][]string{},
		Roles:       map[string]engine.Role{},
	}
}

// Subject adds a known subject.
func (b *Builder) Subject(tenant, subjectType, id string, active bool) {
	if t, ok := b.Tenants[tenant]; ok {
		s := engine.Subject{Type: engine.SubjectType(subjectType), ID: id}
		t.Subjects[s] = engine.SubjectRecord{Subject: s, Active: active}
	}
}

// Group adds a group that is not deleted. builtin marks All members.
func (b *Builder) Group(tenant, id, name string, builtin bool) {
	if t, ok := b.Tenants[tenant]; ok {
		t.Groups[id] = engine.Group{ID: id, Name: name, Builtin: builtin}
	}
}

// Member adds a subject to a group added earlier. A membership in a group
// that did not load, such as a deleted one, is dropped, so it grants nothing.
func (b *Builder) Member(tenant, groupID, subjectType, subjectID string) {
	if t, ok := b.Tenants[tenant]; ok {
		if _, loaded := t.Groups[groupID]; !loaded {
			return
		}
		s := engine.Subject{Type: engine.SubjectType(subjectType), ID: subjectID}
		t.Memberships[s] = append(t.Memberships[s], groupID)
	}
}

// Role adds a custom role. Built-in roles are computed by the engine.
func (b *Builder) Role(tenant, id, name string) {
	if t, ok := b.Tenants[tenant]; ok {
		t.Roles[id] = engine.Role{ID: id, Name: name}
		b.roleTenant[id] = t
	}
}

// Permission adds a permission to a custom role added earlier.
func (b *Builder) Permission(roleID, kindPattern, action string) {
	if t, ok := b.roleTenant[roleID]; ok {
		r := t.Roles[roleID]
		r.Permissions = append(r.Permissions, engine.Permission{KindPattern: kindPattern, Action: engine.Action(action)})
		t.Roles[roleID] = r
	}
}

// Binding adds a binding. Empty kind and resource id mean tenant scope.
// Add bindings in a stable order, so every replica reports the same
// granting binding.
func (b *Builder) Binding(tenant, id, roleID, memberType, memberID, kind, resourceID string) {
	if t, ok := b.Tenants[tenant]; ok {
		t.Bindings = append(t.Bindings, engine.Binding{
			ID:         id,
			RoleID:     roleID,
			MemberType: engine.MemberType(memberType),
			MemberID:   memberID,
			Kind:       kind,
			ResourceID: resourceID,
		})
	}
}

// Kind converts a kind row.
func Kind(name string, actions []string, adminOnly, resourceScoped bool, parentKind string, retired bool) engine.Kind {
	acts := make([]engine.Action, len(actions))
	for i, a := range actions {
		acts[i] = engine.Action(a)
	}
	return engine.Kind{
		Name:           name,
		Actions:        acts,
		AdminOnly:      adminOnly,
		ResourceScoped: resourceScoped,
		ParentKind:     parentKind,
		Retired:        retired,
	}
}

// Revision converts a revision column. Revisions start at 0 and only go up.
func Revision(v int64) uint64 {
	if v < 0 {
		return 0
	}
	return uint64(v)
}

// TenantID returns id in the lowercase form both databases store, and
// whether it is a UUID at all. Postgres compares uuids case-blind and SQLite
// compares text exactly, so both backends normalize ids here first.
func TenantID(id string) (string, bool) {
	if len(id) != 36 {
		return "", false
	}
	for i := range len(id) {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return "", false
			}
		default:
			if !isHex(c) {
				return "", false
			}
		}
	}
	return strings.ToLower(id), true
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

// TenantIDs normalizes ids with TenantID, dropping any that are not UUIDs.
func TenantIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if c, ok := TenantID(id); ok {
			out = append(out, c)
		}
	}
	return out
}
