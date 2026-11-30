package write

import (
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Audit payloads. The audit log is append only and delta reloads read it
// back, so each payload is a JSON object with fixed snake_case keys, the
// proto's field names, never Go field names.

type permissionPayload struct {
	KindPattern string `json:"kind_pattern"`
	Action      string `json:"action"`
}

type rolePayload struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Description string              `json:"description,omitempty"`
	Permissions []permissionPayload `json:"permissions"`
}

func roleAudit(r datastore.Role) rolePayload {
	p := rolePayload{ID: r.ID, Name: r.Name, Description: r.Description, Permissions: []permissionPayload{}}
	for _, perm := range r.Permissions {
		p.Permissions = append(p.Permissions, permissionPayload{KindPattern: perm.KindPattern, Action: string(perm.Action)})
	}
	return p
}

type bindingPayload struct {
	ID         string `json:"id"`
	RoleID     string `json:"role_id"`
	MemberType string `json:"member_type"`
	MemberID   string `json:"member_id"`
	Kind       string `json:"kind,omitempty"`
	ResourceID string `json:"resource_id,omitempty"`
}

func bindingAudit(b engine.Binding) bindingPayload {
	return bindingPayload{
		ID: b.ID, RoleID: b.RoleID, MemberType: string(b.MemberType), MemberID: b.MemberID,
		Kind: b.Kind, ResourceID: b.ResourceID,
	}
}

type groupPayload struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Source     string `json:"source"`
	ExternalID string `json:"external_id,omitempty"`
}

func groupAudit(g datastore.Group) groupPayload {
	return groupPayload{ID: g.ID, Name: g.Name, Source: string(g.Source), ExternalID: g.ExternalID}
}

type subjectRef struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

func refs(subjects []engine.Subject) []subjectRef {
	out := make([]subjectRef, len(subjects))
	for i, s := range subjects {
		out[i] = subjectRef{Type: string(s.Type), ID: s.ID}
	}
	return out
}

type subjectPayload struct {
	subjectRef
	Active      bool   `json:"active"`
	Source      string `json:"source"`
	DisplayName string `json:"display_name,omitempty"`
	Email       string `json:"email,omitempty"`
}

func subjectAudit(s datastore.Subject) subjectPayload {
	return subjectPayload{
		subjectRef: subjectRef{Type: string(s.Subject.Type), ID: s.Subject.ID},
		Active:     s.Active, Source: string(s.Source), DisplayName: s.DisplayName, Email: s.Email,
	}
}

// membersPayload is one membership change: the subjects added to and
// removed from a group, recorded in after.
type membersPayload struct {
	GroupID string       `json:"group_id"`
	Added   []subjectRef `json:"added,omitempty"`
	Removed []subjectRef `json:"removed,omitempty"`
}

// purgePayload matches what purge_resource() records, so the log has one
// shape for a purge however it ran.
type purgePayload struct {
	Kind       string `json:"kind"`
	ResourceID string `json:"resource_id"`
}

// A domain's owner reads kindPayload and domainPayload too, as the changes
// RegisterDomain returns, so neither may hold what an owner must not see.
type kindPayload struct {
	Name           string   `json:"name"`
	Actions        []string `json:"actions"`
	AdminOnly      bool     `json:"admin_only"`
	ResourceScoped bool     `json:"resource_scoped"`
	ParentKind     string   `json:"parent_kind,omitempty"`
	Retired        bool     `json:"retired"`
	DisplayName    string   `json:"display_name,omitempty"`
}

func kindAudit(k engine.Kind) kindPayload {
	p := kindPayload{
		Name: k.Name, Actions: []string{}, AdminOnly: k.AdminOnly, ResourceScoped: k.ResourceScoped,
		ParentKind: k.ParentKind, Retired: k.Retired, DisplayName: k.DisplayName,
	}
	for _, a := range k.Actions {
		p.Actions = append(p.Actions, string(a))
	}
	return p
}

type domainPayload struct {
	Name        string     `json:"name"`
	Owner       subjectRef `json:"owner"`
	DisplayName string     `json:"display_name,omitempty"`
	LogoURL     string     `json:"logo_url,omitempty"`
	DBRole      string     `json:"db_role,omitempty"`
}
