package engine

import (
	"errors"
	"testing"
)

const (
	acme         = "acme"
	everyoneID   = "g-all"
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

// fixture is the worked example from docs/pages/model/how-a-check-decides.mdx.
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
					everyoneID: {ID: everyoneID, Name: "Everyone", Builtin: true},
					dataEngID:  {ID: dataEngID, Name: "data-eng"},
				},
				Memberships: map[Subject][]string{rickastley: {dataEngID}},
				Roles: map[string]Role{
					editorRoleID: {ID: editorRoleID, Name: "Pipeline editor", Permissions: []Permission{
						{KindPattern: "filament.pipeline", Action: Update},
						{KindPattern: "filament.pipeline", Action: Invoke},
					}},
				},
				Bindings: []Binding{
					{ID: "b-default-viewer", RoleID: ViewerRoleID, MemberType: MemberGroup, MemberID: everyoneID},
					{ID: "b-derek-abc123", RoleID: editorRoleID, MemberType: MemberUser, MemberID: "derek", Kind: "filament.pipeline", ResourceID: "abc123"},
				},
			},
			"globex": {ID: "globex", Revision: 7, Groups: map[string]Group{everyoneID: {ID: everyoneID, Name: "Everyone", Builtin: true}}},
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

// A check naming something no snapshot could answer is an error, in a
// missing tenant too.
func TestMisconfigurationErrors(t *testing.T) {
	s := fixture()
	cases := []struct {
		req  Request
		want error
	}{
		{Request{Tenant: acme, Subject: derek, Kind: "filament.nope", Action: Read}, ErrUnknownKind},
		{Request{Tenant: acme, Subject: derek, Kind: "filament.run", Action: Delete, ResourceID: "r-9"}, ErrActionNotSupported},
		{Request{Tenant: acme, Subject: derek, Kind: "filament.pipeline", Action: "fly", ResourceID: "x"}, ErrActionNotSupported},
		{Request{Tenant: acme, Subject: derek, Kind: "filament.pipeline", Action: Update}, ErrMissingResourceID},
		{Request{Tenant: "nobody", Subject: derek, Kind: "filament.nope", Action: Read}, ErrUnknownKind},
		{Request{Tenant: "nobody", Subject: derek, Kind: "filament.run", Action: Delete, ResourceID: "r-9"}, ErrActionNotSupported},
		{Request{Tenant: "nobody", Subject: derek, Kind: "filament.pipeline", Action: Update}, ErrMissingResourceID},
	}
	for _, c := range cases {
		if _, err := s.Check(c.req); !errors.Is(err, c.want) {
			t.Errorf("Check(%+v) error = %v, want %v", c.req, err, c.want)
		}
	}
}

// A tenant the snapshot does not hold denies, at revision 0, and saves
// nobody. It wins over a retired kind.
func TestMissingTenantDenies(t *testing.T) {
	s := fixture()
	for _, kind := range []string{"filament.pipeline", "filament.legacy"} {
		d := check(t, s, Request{Tenant: "nobody", Subject: newcomer, Kind: kind, Action: Read})
		if d.Allowed || d.Reason != TenantNotProvisioned || d.Revision != 0 || d.InstanceRevision != 9 || d.JustInTime {
			t.Errorf("%s in a missing tenant: %+v", kind, d)
		}
	}
}

// A retired kind grants nothing to anyone: not the default Everyone viewer,
// not an Admin, and an unseen user is not saved for it.
func TestRetiredKindDenies(t *testing.T) {
	s := fixture()
	s.Tenants[acme].Bindings = append(s.Tenants[acme].Bindings,
		Binding{ID: "b-ci-admin", RoleID: AdminRoleID, MemberType: MemberService, MemberID: ci.ID})
	for _, who := range []Subject{derek, ci, newcomer} {
		d := check(t, s, Request{Subject: who, Kind: "filament.legacy", Action: Read})
		if d.Allowed || d.Reason != KindRetired || d.Revision != 42 || d.JustInTime {
			t.Errorf("%v on a retired kind: %+v", who, d)
		}
	}
}

func TestExplain(t *testing.T) {
	s := fixture()
	e, err := s.Explain(acme, derek)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Known || !e.Active || len(e.Bindings) != 2 || e.GroupIDs[0] != everyoneID {
		t.Fatalf("explain derek: %+v", e)
	}
	if e.Bindings[0].ViaGroupID != everyoneID || e.Bindings[1].Role.Name != "Pipeline editor" {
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

func TestIsAdmin(t *testing.T) {
	s := fixture()
	acmeTenant := s.Tenants[acme]
	acmeTenant.Bindings = append(acmeTenant.Bindings,
		Binding{ID: "b-derek-admin", RoleID: AdminRoleID, MemberType: MemberUser, MemberID: "derek"},
		Binding{ID: "b-data-eng-admin", RoleID: AdminRoleID, MemberType: MemberGroup, MemberID: dataEngID},
		Binding{ID: "b-ci-admin-one", RoleID: AdminRoleID, MemberType: MemberService, MemberID: ci.ID, Kind: "filament.pipeline", ResourceID: "abc123"},
	)
	for _, tc := range []struct {
		name    string
		tenant  string
		subject Subject
		want    bool
	}{
		{"direct binding", acme, derek, true},
		{"through a group", acme, rickastley, true},
		{"admin on one resource only", acme, ci, false},
		{"unseen user", acme, newcomer, false},
		{"another tenant", "globex", derek, false},
		{"unknown tenant", "initech", derek, false},
	} {
		if got := s.IsAdmin(tc.tenant, tc.subject); got != tc.want {
			t.Errorf("%s: IsAdmin = %v, want %v", tc.name, got, tc.want)
		}
	}

	// Inactive subjects lose Admin, and Everyone holding Admin does not
	// make an unseen user an Admin.
	acmeTenant.Subjects[derek] = SubjectRecord{Subject: derek, Active: false}
	acmeTenant.Bindings = append(acmeTenant.Bindings, Binding{ID: "b-all-admin", RoleID: AdminRoleID, MemberType: MemberGroup, MemberID: everyoneID})
	if s.IsAdmin(acme, derek) {
		t.Error("an inactive subject is an Admin")
	}
	if s.IsAdmin(acme, newcomer) {
		t.Error("an unseen user is an Admin through Everyone")
	}
}

func TestAdmits(t *testing.T) {
	s := fixture()
	s.Tenants[acme].Subjects[rickastley] = SubjectRecord{Subject: rickastley, Active: false}
	for _, tc := range []struct {
		name    string
		tenant  string
		subject Subject
		want    bool
	}{
		{"known and active", acme, derek, true},
		{"known and inactive", acme, rickastley, false},
		{"an unseen user", acme, newcomer, true},
		{"an unknown service", acme, Subject{Type: Service, ID: "robot"}, false},
		{"a tenant the snapshot lacks", "initech", derek, false},
	} {
		if got := s.Admits(tc.tenant, tc.subject); got != tc.want {
			t.Errorf("%s: Admits = %v, want %v", tc.name, got, tc.want)
		}
	}
}
