package engine

import (
	"errors"
	"slices"
	"testing"
)

const (
	acme         = "acme"
	allMembersID = "g-all"
	dataEngID    = "g-data-eng"
	editorRoleID = "r-pipeline-editor"
	opRoleID     = "r-pipeline-operator"
)

var (
	derek      = Subject{Type: User, ID: "derek"}
	rickastley = Subject{Type: User, ID: "rickastley"}
	ci         = Subject{Type: Service, ID: "ci-deployer"}
	newcomer   = Subject{Type: User, ID: "first-sign-in"}
)

// fixture is the worked example from docs/pages/guides/concepts/overview.mdx.
// Derek holds a resource-scoped Pipeline editor role on pipeline abc123 and
// reads everything else through the default Everyone -> Viewer binding.
func fixture() *Snapshot {
	all := []Action{Read, Create, Update, Delete, Invoke}
	return &Snapshot{
		Kinds: map[string]Kind{
			"filament.pipeline":   {Name: "filament.pipeline", Actions: all, ResourceScoped: true},
			"filament.run":        {Name: "filament.run", Actions: []Action{Read}, ParentKind: "filament.pipeline"},
			"filament.connection": {Name: "filament.connection", Actions: []Action{Read, Create, Update, Delete, Use}, ResourceScoped: true},
			"filament.host":       {Name: "filament.host", Actions: []Action{Read, Update}, AdminOnly: true},
			"latchkey.binding":    {Name: "latchkey.binding", Actions: []Action{Read, Create, Delete}},
			"filament.legacy":     {Name: "filament.legacy", Actions: []Action{Read}, Retired: true},
		},
		Tenants: map[string]*Tenant{
			acme: {
				ID:       acme,
				Revision: 42,
				Subjects: map[Subject]SubjectRecord{
					derek:      {Subject: derek, Active: true},
					rickastley: {Subject: rickastley, Active: true},
					ci:         {Subject: ci, Active: true},
				},
				Groups: map[string]Group{
					allMembersID: {ID: allMembersID, Name: "Everyone", Source: GroupBuiltin},
					dataEngID:    {ID: dataEngID, Name: "data-eng"},
				},
				Memberships: map[Subject][]string{rickastley: {dataEngID}},
				Roles: map[string]Role{
					editorRoleID: {ID: editorRoleID, Name: "Pipeline editor", Permissions: []Permission{
						{KindPattern: "filament.pipeline", Action: Update},
						{KindPattern: "filament.pipeline", Action: Invoke},
					}},
				},
				Bindings: []Binding{
					{ID: "b-default-viewer", RoleID: ViewerRoleID, MemberType: MemberGroup, MemberID: allMembersID},
					{ID: "b-derek-abc123", RoleID: editorRoleID, MemberType: MemberUser, MemberID: "derek", Kind: "filament.pipeline", ResourceID: "abc123"},
				},
			},
			"globex": {ID: "globex", Revision: 7, Groups: map[string]Group{allMembersID: {ID: allMembersID, Name: "Everyone", Source: GroupBuiltin}}},
		},
		InstanceRevision: 9,
	}
}

func check(t *testing.T, s *Snapshot, r Request) Decision {
	t.Helper()
	if r.Tenant == "" {
		r.Tenant = acme
	}
	d, err := s.Check(r)
	if err != nil {
		t.Fatalf("Check(%+v): %v", r, err)
	}
	return d
}

// The worked example's table, call by call. Calls with several checks pass
// only when all of them do, as CheckBatch does.
func TestWorkedExample(t *testing.T) {
	s := fixture()
	pipeline := func(a Action, id string) Request {
		return Request{Subject: derek, Kind: "filament.pipeline", Action: a, ResourceID: id}
	}
	cases := []struct {
		call    string
		checks  []Request
		allowed bool
		binding string
		reason  DenyReason
	}{
		{"UpdatePipeline abc123", []Request{pipeline(Update, "abc123")}, true, "b-derek-abc123", NotDenied},
		{"RunPipeline abc123", []Request{pipeline(Invoke, "abc123")}, true, "b-derek-abc123", NotDenied},
		{"GetPipeline abc123", []Request{pipeline(Read, "abc123")}, true, "b-default-viewer", NotDenied},
		// The SDK's parent resolver maps run r-9 to pipeline abc123 before checking.
		{"SignalRun r-9", []Request{pipeline(Invoke, "abc123")}, true, "b-derek-abc123", NotDenied},
		{"DeletePipeline abc123", []Request{pipeline(Delete, "abc123")}, false, "", NoBinding},
		{"UpdatePipeline def456", []Request{pipeline(Update, "def456")}, false, "", NoBinding},
		{"CreatePipelineVersion abc123 using prod-db", []Request{
			pipeline(Update, "abc123"),
			{Subject: derek, Kind: "filament.connection", Action: Use, ResourceID: "prod-db"},
		}, false, "", NoBinding},
		{"CreatePipelineSchedule on abc123", []Request{pipeline(Update, "abc123"), pipeline(Invoke, "abc123")}, true, "b-derek-abc123", NotDenied},
		{"ListHosts", []Request{{Subject: derek, Kind: "filament.host", Action: Read}}, false, "", NoBinding},
		{"GetPipeline abc123 as service:ci-deployer", []Request{{Subject: ci, Kind: "filament.pipeline", Action: Read}}, false, "", NoBinding},
	}
	for _, c := range cases {
		t.Run(c.call, func(t *testing.T) {
			for i := range c.checks {
				c.checks[i].Tenant = acme
			}
			ds, allowed, err := s.CheckAll(c.checks)
			if err != nil {
				t.Fatal(err)
			}
			if allowed != c.allowed {
				t.Fatalf("allowed = %v, want %v (%+v)", allowed, c.allowed, ds)
			}
			last := ds[len(ds)-1]
			if c.allowed && last.BindingID != c.binding {
				t.Errorf("binding = %q, want %q", last.BindingID, c.binding)
			}
			if !c.allowed {
				var reason DenyReason
				for _, d := range ds {
					if !d.Allowed {
						reason = d.Reason
					}
				}
				if reason != c.reason {
					t.Errorf("reason = %v, want %v", reason, c.reason)
				}
			}
			for _, d := range ds {
				if d.Revision != 42 {
					t.Errorf("revision = %d, want 42", d.Revision)
				}
				if d.InstanceRevision != 9 {
					t.Errorf("instance revision = %d, want 9", d.InstanceRevision)
				}
			}
		})
	}
}

func TestBuiltinRoles(t *testing.T) {
	s := fixture()
	acmeT := s.Tenants[acme]
	acmeT.Bindings = append(acmeT.Bindings,
		Binding{ID: "b-rickastley-admin", RoleID: AdminRoleID, MemberType: MemberUser, MemberID: "rickastley"},
		Binding{ID: "b-ci-creator", RoleID: CreatorRoleID, MemberType: MemberService, MemberID: "ci-deployer"},
	)
	cases := []struct {
		name    string
		req     Request
		allowed bool
	}{
		{"admin reaches admin-only kinds", Request{Subject: rickastley, Kind: "filament.host", Action: Update, ResourceID: "h1"}, true},
		{"admin reaches latchkey kinds", Request{Subject: rickastley, Kind: "latchkey.binding", Action: Delete, ResourceID: "b1"}, true},
		{"creator writes ordinary kinds", Request{Subject: ci, Kind: "filament.pipeline", Action: Delete, ResourceID: "abc123"}, true},
		{"creator cannot reach admin-only kinds", Request{Subject: ci, Kind: "filament.host", Action: Read}, false},
		{"creator cannot reach latchkey kinds", Request{Subject: ci, Kind: "latchkey.binding", Action: Read}, false},
		{"viewer reads but does not write", Request{Subject: derek, Kind: "filament.connection", Action: Update, ResourceID: "prod-db"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if d := check(t, s, c.req); d.Allowed != c.allowed {
				t.Fatalf("allowed = %v, want %v (%+v)", d.Allowed, c.allowed, d)
			}
		})
	}
}

func TestCustomRoles(t *testing.T) {
	s := fixture()
	acmeT := s.Tenants[acme]
	acmeT.Roles["r-everything"] = Role{ID: "r-everything", Name: "Everything", Permissions: []Permission{
		{KindPattern: "filament.*", Action: Read},
		{KindPattern: "filament.*", Action: Update},
		{KindPattern: "latchkey.binding", Action: Read},
	}}
	acmeT.Bindings = append(acmeT.Bindings, Binding{ID: "b-data-eng", RoleID: "r-everything", MemberType: MemberGroup, MemberID: dataEngID})

	if d := check(t, s, Request{Subject: rickastley, Kind: "filament.connection", Action: Update, ResourceID: "prod-db"}); !d.Allowed || d.BindingID != "b-data-eng" {
		t.Errorf("wildcard through a group: %+v", d)
	}
	if d := check(t, s, Request{Subject: rickastley, Kind: "filament.host", Action: Update, ResourceID: "h1"}); d.Allowed {
		t.Error("a wildcard matched an admin-only kind")
	}
	if d := check(t, s, Request{Subject: rickastley, Kind: "latchkey.binding", Action: Read}); d.Allowed {
		t.Error("a custom role reached a latchkey kind")
	}
}

// read and create take effect only through tenant-scoped bindings, so a
// role like Pipeline operator still works without the default Viewer.
func TestReadAndCreateNeedTenantScope(t *testing.T) {
	s := fixture()
	acmeT := s.Tenants[acme]
	acmeT.Bindings = acmeT.Bindings[1:] // remove Everyone -> Viewer
	acmeT.Roles[opRoleID] = Role{ID: opRoleID, Name: "Pipeline operator", Permissions: []Permission{
		{KindPattern: "filament.pipeline", Action: Read},
		{KindPattern: "filament.pipeline", Action: Invoke},
	}}

	acmeT.Bindings = append(acmeT.Bindings, Binding{ID: "b-op-resource", RoleID: opRoleID, MemberType: MemberUser, MemberID: "rickastley", Kind: "filament.pipeline", ResourceID: "abc123"})
	if d := check(t, s, Request{Subject: rickastley, Kind: "filament.pipeline", Action: Read}); d.Allowed {
		t.Error("read allowed through a resource-scoped binding")
	}
	if d := check(t, s, Request{Subject: rickastley, Kind: "filament.pipeline", Action: Invoke, ResourceID: "abc123"}); !d.Allowed {
		t.Error("invoke denied on the bound resource")
	}

	acmeT.Bindings = append(acmeT.Bindings, Binding{ID: "b-op-tenant", RoleID: opRoleID, MemberType: MemberUser, MemberID: "rickastley"})
	if d := check(t, s, Request{Subject: rickastley, Kind: "filament.pipeline", Action: Read}); !d.Allowed || d.BindingID != "b-op-tenant" {
		t.Errorf("read through a tenant-scoped custom role: %+v", d)
	}
	if d := check(t, s, Request{Subject: derek, Kind: "filament.pipeline", Action: Read}); d.Allowed {
		t.Error("derek still reads after the default Viewer binding was removed")
	}
}

func TestSubjects(t *testing.T) {
	s := fixture()
	acmeT := s.Tenants[acme]

	d := check(t, s, Request{Subject: newcomer, Kind: "filament.pipeline", Action: Read})
	if !d.Allowed || !d.JustInTime {
		t.Errorf("unseen user should be known, active and in Everyone: %+v", d)
	}
	if d := check(t, s, Request{Subject: Subject{Type: Service, ID: "stranger"}, Kind: "filament.pipeline", Action: Read}); d.Allowed || d.Reason != SubjectUnknown {
		t.Errorf("unknown service: %+v", d)
	}
	acmeT.Subjects[derek] = SubjectRecord{Subject: derek, Active: false}
	if d := check(t, s, Request{Subject: derek, Kind: "filament.pipeline", Action: Update, ResourceID: "abc123"}); d.Allowed || d.Reason != SubjectInactive {
		t.Errorf("inactive subject: %+v", d)
	}
}

func TestImpersonationIsReadOnly(t *testing.T) {
	s := fixture()
	staff := &Subject{Type: User, ID: "support"}
	if d := check(t, s, Request{Subject: derek, Kind: "filament.pipeline", Action: Update, ResourceID: "abc123", Actor: staff}); d.Allowed || d.Reason != ImpersonationNotAllowed {
		t.Errorf("impersonated update: %+v", d)
	}
	if d := check(t, s, Request{Subject: derek, Kind: "filament.pipeline", Action: Read, Actor: staff}); !d.Allowed {
		t.Errorf("impersonated read: %+v", d)
	}
}

func TestTenantIsolation(t *testing.T) {
	s := fixture()
	d := check(t, s, Request{Tenant: "globex", Subject: derek, Kind: "filament.pipeline", Action: Update, ResourceID: "abc123"})
	if d.Allowed {
		t.Error("acme's binding applied in globex")
	}
	// A binding naming a role from another tenant never resolves.
	s.Tenants["globex"].Bindings = []Binding{{ID: "b-x", RoleID: editorRoleID, MemberType: MemberUser, MemberID: "derek"}}
	if d := check(t, s, Request{Tenant: "globex", Subject: derek, Kind: "filament.pipeline", Action: Update, ResourceID: "abc123"}); d.Allowed {
		t.Error("a role from another tenant was used")
	}
}

// A binding with only one of kind and resource id set is malformed. It
// grants nothing, rather than falling back to tenant scope.
func TestMalformedBindingGrantsNothing(t *testing.T) {
	for _, b := range []Binding{
		{ID: "b-no-kind", RoleID: AdminRoleID, MemberType: MemberUser, MemberID: "derek", ResourceID: "abc123"},
		{ID: "b-no-resource", RoleID: AdminRoleID, MemberType: MemberUser, MemberID: "derek", Kind: "filament.pipeline"},
	} {
		s := fixture()
		s.Tenants[acme].Bindings = append(s.Tenants[acme].Bindings, b)
		if d := check(t, s, Request{Subject: derek, Kind: "filament.pipeline", Action: Delete, ResourceID: "abc123"}); d.Allowed {
			t.Errorf("%s granted: %+v", b.ID, d)
		}
	}
}

func TestMisconfigurationErrors(t *testing.T) {
	s := fixture()
	cases := []struct {
		req  Request
		want error
	}{
		{Request{Tenant: "nobody", Subject: derek, Kind: "filament.pipeline", Action: Read}, ErrTenantNotProvisioned},
		{Request{Tenant: acme, Subject: derek, Kind: "filament.nope", Action: Read}, ErrUnknownKind},
		{Request{Tenant: acme, Subject: derek, Kind: "filament.legacy", Action: Read}, ErrKindRetired},
		{Request{Tenant: acme, Subject: derek, Kind: "filament.run", Action: Delete, ResourceID: "r-9"}, ErrActionNotSupported},
		{Request{Tenant: acme, Subject: derek, Kind: "filament.pipeline", Action: "fly", ResourceID: "x"}, ErrActionNotSupported},
		{Request{Tenant: acme, Subject: derek, Kind: "filament.pipeline", Action: Update}, ErrMissingResourceID},
	}
	for _, c := range cases {
		if _, err := s.Check(c.req); !errors.Is(err, c.want) {
			t.Errorf("Check(%+v) error = %v, want %v", c.req, err, c.want)
		}
	}
}

func TestExplain(t *testing.T) {
	s := fixture()
	e, err := s.Explain(acme, derek)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Known || !e.Active || len(e.Bindings) != 2 || e.GroupIDs[0] != allMembersID {
		t.Fatalf("explain derek: %+v", e)
	}
	if e.Bindings[0].ViaGroupID != allMembersID || e.Bindings[1].Role.Name != "Pipeline editor" {
		t.Errorf("bindings: %+v", e.Bindings)
	}
	if e, _ := s.Explain(acme, Subject{Type: User, ID: "typo"}); e.Known {
		t.Error("a mistyped id reported as known")
	}
}

func TestGrantsOnResource(t *testing.T) {
	kinds := fixture().Kinds
	pipeline, host := kinds["filament.pipeline"], kinds["filament.host"]
	editor := Role{ID: "r", Permissions: []Permission{{KindPattern: "filament.pipeline", Action: Update}}}
	reader := Role{ID: "r", Permissions: []Permission{{KindPattern: "filament.pipeline", Action: Read}}}
	cases := map[string]struct {
		role Role
		kind Kind
		want bool
	}{
		"creator":               {BuiltinRoles[CreatorRoleID], pipeline, true},
		"viewer only reads":     {BuiltinRoles[ViewerRoleID], pipeline, false},
		"a custom update":       {editor, pipeline, true},
		"a custom read only":    {reader, pipeline, false},
		"creator on admin-only": {BuiltinRoles[CreatorRoleID], host, false},
		"admin on admin-only":   {BuiltinRoles[AdminRoleID], host, true},
	}
	for name, c := range cases {
		if got := c.role.GrantsOnResource(c.kind); got != c.want {
			t.Errorf("%s: GrantsOnResource = %v, want %v", name, got, c.want)
		}
	}
}

// An Admin holds the role across the tenant, directly or through a group,
// and only while active. A resource-scoped Admin binding is not enough.
func TestIsAdmin(t *testing.T) {
	s := fixture()
	acmeT := s.Tenants[acme]
	inactive := Subject{Type: User, ID: "gone"}
	acmeT.Subjects[inactive] = SubjectRecord{Subject: inactive, Active: false}
	acmeT.Bindings = append(acmeT.Bindings,
		Binding{ID: "b-data-eng-admin", RoleID: AdminRoleID, MemberType: MemberGroup, MemberID: dataEngID},
		Binding{ID: "b-ci-admin", RoleID: AdminRoleID, MemberType: MemberService, MemberID: "ci-deployer"},
		Binding{ID: "b-gone-admin", RoleID: AdminRoleID, MemberType: MemberUser, MemberID: "gone"},
		Binding{ID: "b-derek-abc123-admin", RoleID: AdminRoleID, MemberType: MemberUser, MemberID: "derek", Kind: "filament.pipeline", ResourceID: "abc123"},
	)
	for _, c := range []struct {
		name    string
		tenant  string
		subject Subject
		want    bool
	}{
		{"through a group", acme, rickastley, true},
		{"a service bound directly", acme, ci, true},
		{"an inactive subject", acme, inactive, false},
		{"bound on one resource only", acme, derek, false},
		{"a user with no binding", acme, newcomer, false},
		{"an unknown service", acme, Subject{Type: Service, ID: "stranger"}, false},
		{"another tenant", "globex", rickastley, false},
		{"a tenant that is not provisioned", "initech", rickastley, false},
	} {
		if got := s.IsAdmin(c.tenant, c.subject); got != c.want {
			t.Errorf("%s: IsAdmin = %v, want %v", c.name, got, c.want)
		}
	}

	// Everyone bound to Admin makes every user, even one not yet saved,
	// an Admin, as Check would.
	acmeT.Bindings = append(acmeT.Bindings, Binding{ID: "b-all-admin", RoleID: AdminRoleID, MemberType: MemberGroup, MemberID: allMembersID})
	if !s.IsAdmin(acme, newcomer) {
		t.Error("a new user is not an Admin through Everyone")
	}
}

// A built-in role's grants are every kind and action it holds, retired kinds
// left out. A custom role's grants expand its wildcards.
func TestGrants(t *testing.T) {
	kinds := fixture().Kinds
	count := func(perms []Permission, kind string) int {
		n := 0
		for _, p := range perms {
			if p.KindPattern == kind {
				n++
			}
		}
		return n
	}
	admin := BuiltinRoles[AdminRoleID].Grants(kinds)
	if count(admin, "filament.host") != 2 || count(admin, "latchkey.binding") != 3 || count(admin, "filament.legacy") != 0 {
		t.Errorf("admin grants = %v", admin)
	}
	creator := BuiltinRoles[CreatorRoleID].Grants(kinds)
	if count(creator, "filament.pipeline") != 5 || count(creator, "filament.host") != 0 || count(creator, "latchkey.binding") != 0 {
		t.Errorf("creator grants = %v", creator)
	}
	viewer := BuiltinRoles[ViewerRoleID].Grants(kinds)
	for _, p := range viewer {
		if p.Action != Read {
			t.Errorf("viewer grants %v", p)
		}
	}
	if len(viewer) != 3 {
		t.Errorf("viewer grants = %v, want read on pipeline, run and connection", viewer)
	}
	custom := Role{ID: "r", Permissions: []Permission{{KindPattern: "filament.*", Action: Update}}}.Grants(kinds)
	want := []Permission{{KindPattern: "filament.connection", Action: Update}, {KindPattern: "filament.pipeline", Action: Update}}
	if !slices.Equal(custom, want) {
		t.Errorf("custom grants = %v, want %v", custom, want)
	}
}

// IsActive matches what Check lets act: a known active subject, or a user
// not yet saved, in a provisioned tenant.
func TestIsActive(t *testing.T) {
	s := fixture()
	gone := Subject{Type: User, ID: "gone"}
	s.Tenants[acme].Subjects[gone] = SubjectRecord{Subject: gone, Active: false}
	for _, c := range []struct {
		name    string
		tenant  string
		subject Subject
		want    bool
	}{
		{"a known user", acme, derek, true},
		{"a known service", acme, ci, true},
		{"a user not yet saved", acme, newcomer, true},
		{"an inactive subject", acme, gone, false},
		{"an unknown service", acme, Subject{Type: Service, ID: "stranger"}, false},
		{"a tenant that is not provisioned", "initech", derek, false},
	} {
		if got := s.IsActive(c.tenant, c.subject); got != c.want {
			t.Errorf("%s: IsActive = %v, want %v", c.name, got, c.want)
		}
	}
}
