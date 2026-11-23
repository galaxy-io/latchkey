package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Action is the one fixed vocabulary every product shares.
type Action string

// The shared actions.
const (
	Read   Action = "read"
	Create Action = "create"
	Update Action = "update"
	Delete Action = "delete"
	Invoke Action = "invoke"
	Use    Action = "use"
)

// Valid reports whether a is in the shared vocabulary.
func (a Action) Valid() bool {
	switch a {
	case Read, Create, Update, Delete, Invoke, Use:
		return true
	}
	return false
}

// TenantOnly reports whether a takes effect only through tenant-scoped
// bindings. Read covers the whole tenant, and create has no resource yet.
func (a Action) TenantOnly() bool { return a == Read || a == Create }

// SubjectType is a user or a service.
type SubjectType string

// Subject types.
const (
	User    SubjectType = "user"
	Service SubjectType = "service"
)

// Subject is identified by its type and the id the request path carries.
type Subject struct {
	Type SubjectType
	ID   string
}

// String formats the subject as type:id, e.g. user:derek.
func (s Subject) String() string { return string(s.Type) + ":" + s.ID }

// ParseSubject reads a subject written as type:id, the form String prints.
// The id is everything after the first colon, so it may hold colons itself,
// as in service:system:serviceaccount:t-123:filament. Space around the
// subject is refused, so a stray space never becomes part of the id.
func ParseSubject(s string) (Subject, error) {
	if strings.TrimSpace(s) != s {
		return Subject{}, fmt.Errorf("subject %q has space around it", s)
	}
	typ, id, _ := strings.Cut(s, ":")
	subject := Subject{Type: SubjectType(typ), ID: id}
	if (subject.Type != User && subject.Type != Service) || id == "" {
		return Subject{}, fmt.Errorf("subject %q is not user:<id> or service:<id>", s)
	}
	return subject, nil
}

// Kind is a domain's resource type, named domain.type.
type Kind struct {
	Name           string
	Actions        []Action
	AdminOnly      bool
	ResourceScoped bool
	ParentKind     string
	Retired        bool
	// DisplayName is what people see. Empty shows the name as it is.
	// It decides nothing.
	DisplayName string
}

// Domain is the part of the kind's name before the dot.
func (k Kind) Domain() string {
	domain, _, _ := strings.Cut(k.Name, ".")
	return domain
}

// Supports reports whether the kind declares action a.
func (k Kind) Supports(a Action) bool { return slices.Contains(k.Actions, a) }

// restricted kinds are reachable only through Admin: admin-only kinds and
// Latchkey's own latchkey.* kinds. No custom role, wildcard or not, ever
// matches them, even a kind that becomes admin only later.
func (k Kind) restricted() bool { return k.AdminOnly || k.Domain() == "latchkey" }

// Built-in role ids, shared by every tenant. They match the rows the first
// Postgres and SQLite migrations insert.
const (
	AdminRoleID   = "00000000-0000-0000-0000-000000000001"
	CreatorRoleID = "00000000-0000-0000-0000-000000000002"
	ViewerRoleID  = "00000000-0000-0000-0000-000000000003"
)

// Permission pairs a kind pattern with an action. A pattern is an exact
// kind ("filament.pipeline") or a domain wildcard ("filament.*").
type Permission struct {
	KindPattern string
	Action      Action
}

func (p Permission) matches(kind string) bool {
	if domain, ok := strings.CutSuffix(p.KindPattern, ".*"); ok {
		return strings.HasPrefix(kind, domain+".")
	}
	return p.KindPattern == kind
}

// Role is a named set of permissions. Built-in roles carry no permissions;
// theirs are computed from the kinds.
type Role struct {
	ID          string
	Name        string
	Permissions []Permission
}

// Builtin reports whether r is Admin, Creator or Viewer.
func (r Role) Builtin() bool {
	return r.ID == AdminRoleID || r.ID == CreatorRoleID || r.ID == ViewerRoleID
}

// GrantsOnResource reports whether r can grant anything on a single
// resource of kind, an action that is not tenant only. A resource-scoped
// binding of a role that cannot would never be enforced.
func (r Role) GrantsOnResource(kind Kind) bool {
	return slices.ContainsFunc(kind.Actions, func(a Action) bool {
		return !a.TenantOnly() && r.holds(kind, a)
	})
}

// Grants lists every kind and action r holds among kinds, one exact kind
// per permission, by kind name and then action. Retired kinds grant
// nothing, so they are left out. It is how a built-in role's permissions
// are shown.
func (r Role) Grants(kinds map[string]Kind) []Permission {
	var grants []Permission
	for _, name := range slices.Sorted(maps.Keys(kinds)) {
		kind := kinds[name]
		if kind.Retired {
			continue
		}
		for _, a := range kind.Actions {
			if r.holds(kind, a) {
				grants = append(grants, Permission{KindPattern: kind.Name, Action: a})
			}
		}
	}
	return grants
}

// holds reports whether the role grants action on kind. The caller has
// already checked that the kind supports the action.
func (r Role) holds(kind Kind, action Action) bool {
	switch r.ID {
	case AdminRoleID:
		return true
	case CreatorRoleID:
		return !kind.restricted()
	case ViewerRoleID:
		return action == Read && !kind.restricted()
	}
	if kind.restricted() {
		return false
	}
	return slices.ContainsFunc(r.Permissions, func(p Permission) bool {
		return p.Action == action && p.matches(kind.Name)
	})
}

// BuiltinRoles are the three roles every tenant shares, named as the API and
// the schema name them.
var BuiltinRoles = map[string]Role{
	AdminRoleID:   {ID: AdminRoleID, Name: "admin"},
	CreatorRoleID: {ID: CreatorRoleID, Name: "creator"},
	ViewerRoleID:  {ID: ViewerRoleID, Name: "viewer"},
}

// MemberType is who a binding names. It folds the subject type in, so user
// ids can never collide with service ids.
type MemberType string

// Member types a binding can name.
const (
	MemberUser    MemberType = "user"
	MemberService MemberType = "service"
	MemberGroup   MemberType = "group"
)

// Binding gives a role to a member at a scope. An empty Kind and ResourceID
// mean tenant scope; both set mean one resource of one kind.
type Binding struct {
	ID         string
	RoleID     string
	MemberType MemberType
	MemberID   string
	Kind       string
	ResourceID string
}

// TenantScoped reports whether the binding covers the whole tenant. A
// binding with only one of Kind and ResourceID set is malformed: it is
// neither tenant nor resource scoped, so it grants nothing.
func (b Binding) TenantScoped() bool { return b.Kind == "" && b.ResourceID == "" }

// SubjectRecord is a subject the tenant knows, synced from the directory,
// added by hand or saved just in time.
type SubjectRecord struct {
	Subject Subject
	Active  bool
}

// Group is a flat set of subjects. The built-in Everyone group holds
// every active user and is computed, never stored.
type Group struct {
	ID      string
	Name    string
	Builtin bool
}

// Tenant is one tenant's slice of the snapshot.
type Tenant struct {
	ID       string
	Revision uint64
	Subjects map[Subject]SubjectRecord
	Groups   map[string]Group
	// Memberships lists each subject's stored groups. Everyone is
	// implied for every user and never listed here.
	Memberships map[Subject][]string
	// Roles holds the tenant's custom roles by id.
	Roles    map[string]Role
	Bindings []Binding
}

// Everyone returns the tenant's built-in Everyone group.
func (t *Tenant) Everyone() (Group, bool) {
	for _, g := range t.Groups {
		if g.Builtin {
			return g, true
		}
	}
	return Group{}, false
}

// role resolves a binding's role: a built-in, or one of this tenant's own
// custom roles. A custom role from another tenant never resolves.
func (t *Tenant) role(id string) (Role, bool) {
	if r, ok := BuiltinRoles[id]; ok {
		return r, true
	}
	r, ok := t.Roles[id]
	return r, ok
}

// Snapshot is everything a check reads: the kinds every tenant shares and
// each tenant's policy.
type Snapshot struct {
	Kinds   map[string]Kind
	Tenants map[string]*Tenant
	// InstanceRevision counts domain and kind changes. It is separate from
	// each tenant's access revision.
	InstanceRevision uint64
}
