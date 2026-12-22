package storetest

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Audit is one audit log entry as a backend's test reads it back.
type Audit struct {
	Operation    string
	Revision     uint64
	Actor        string
	Impersonator string
}

// AuditFunc reads the audit entries of a tenant, or of the instance when
// tenant is empty, oldest first. The audit log has no Reader method yet, so
// each backend's test supplies one.
type AuditFunc func(t *testing.T, tenant string) []Audit

// Writes checks a backend keeps the Writer contract. s must be migrated.
// Each case uses its own tenant and domain, so cases share s and run
// against data other tests left.
func Writes(t *testing.T, s datastore.Store, audits AuditFunc) {
	cases := map[string]func(*testing.T, *fixture){
		"ensure tenant":         testEnsureTenant,
		"starting groups":       testStartingGroups,
		"ensure admin":          testEnsureAdmin,
		"revision rule":         testRevisionRule,
		"concurrent writes":     testConcurrentWrites,
		"roles":                 testRoles,
		"role updates":          testRoleUpdates,
		"role made again":       testRoleRemade,
		"bindings":              testBindings,
		"groups":                testGroups,
		"subjects":              testSubjects,
		"tenant isolation":      testTenantIsolation,
		"unprovisioned tenant":  testUnprovisioned,
		"domains":               testDomains,
		"kind parents":          testKindParents,
		"display names":         testDisplayNames,
		"database roles":        testDBRoles,
		"retiring":              testRetiring,
		"unscoping":             testUnscoping,
		"read your writes":      testReadYourWrites,
		"last admin":            testLastAdmin,
		"admins not counted":    testAdminsThatDoNotCount,
		"admins through groups": testAdminsThroughGroups,
		"audit reads":           testAuditReads,
		"instance audit reads":  testInstanceAuditReads,
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) { test(t, newFixture(t, s, audits)) })
	}
}

var actor = datastore.Actor{ID: "user:tester"}

// fixture is a fresh tenant and a fresh domain with three kinds, as in the
// worked example: <domain>.pipeline, <domain>.run and <domain>.host.
type fixture struct {
	s      datastore.Store
	audits AuditFunc
	tenant string
	domain string
	rev    uint64
}

func newFixture(t *testing.T, s datastore.Store, audits AuditFunc) *fixture {
	t.Helper()
	f := &fixture{s: s, audits: audits, tenant: newTenantID(), domain: "d" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]}
	all := []engine.Action{engine.Read, engine.Create, engine.Update, engine.Delete, engine.Invoke}
	f.mustInstance(t, 1, func(tx datastore.InstanceTx) error {
		if err := tx.SetDomainOwners(t.Context(), map[string]engine.Subject{f.domain: f.owner()}); err != nil {
			return err
		}
		_, _, err := tx.RegisterDomain(t.Context(), datastore.DomainSpec{Name: f.domain, Version: "v1.0.0", Kinds: []engine.Kind{
			{Name: f.kind("pipeline"), Actions: all, ResourceScoped: true},
			{Name: f.kind("run"), Actions: []engine.Action{engine.Read}, ParentKind: f.kind("pipeline")},
			{Name: f.kind("host"), Actions: []engine.Action{engine.Read, engine.Update}, AdminOnly: true, ResourceScoped: true},
		}})
		return err
	})
	var err error
	if _, f.rev, err = s.EnsureTenant(t.Context(), f.tenant, nil, actor); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) kind(name string) string { return f.domain + "." + name }

// owner is the fixture domain's owner, as newFixture records it.
func (f *fixture) owner() engine.Subject { return engine.Subject{Type: engine.Service, ID: f.domain} }

// newTenantID returns a fresh tenant id shaped like an identity provider's
// organization id, upper case included, since tenant ids are opaque.
func newTenantID() string {
	return "org_" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", ""))
}

// mustWrite runs fn as a tenant write and checks it as checkChange does.
func (f *fixture) mustWrite(t *testing.T, want uint64, fn func(datastore.TenantTx) error) {
	t.Helper()
	n := len(f.audits(t, f.tenant))
	rev, err := f.s.WriteTenant(t.Context(), f.tenant, actor, fn)
	if err != nil {
		t.Fatal(err)
	}
	checkChange(t, f.rev, want, rev, f.audits(t, f.tenant)[n:])
	f.rev = rev
}

// wantErr runs fn as a tenant write and checks it fails with want and
// changes nothing: not the revision, the audit log or any of the tenant's
// rows, even when fn changed some before it failed.
func (f *fixture) wantErr(t *testing.T, want error, fn func(datastore.TenantTx) error) {
	t.Helper()
	n := len(f.audits(t, f.tenant))
	before := policyOf(t, f.s, f.tenant)
	if _, err := f.s.WriteTenant(t.Context(), f.tenant, actor, fn); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
	checkUnchanged(t, f.rev, f.revision(t), n, len(f.audits(t, f.tenant)))
	checkSamePolicy(t, before, policyOf(t, f.s, f.tenant))
}

// tenantRows is everything stored for one tenant: the policy the snapshot
// loads, and the records the management API reads, which add sources,
// display names, emails, descriptions, external ids and who made each
// binding.
type tenantRows struct {
	Policy   *engine.Tenant
	Subjects []datastore.Subject
	Groups   []datastore.Group
	Roles    []datastore.Role
	Bindings []datastore.Binding
}

// policyOf reads a tenant's rows, in an order that does not depend on how
// the backend returned them.
func policyOf(t *testing.T, r interface {
	datastore.Reader
	datastore.TenantReader
}, tenant string,
) tenantRows {
	t.Helper()
	p, err := r.LoadTenant(t.Context(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	for s := range p.Memberships {
		slices.Sort(p.Memberships[s])
	}
	slices.SortFunc(p.Bindings, func(a, b engine.Binding) int { return strings.Compare(a.ID, b.ID) })
	rows := tenantRows{Policy: p}
	all := datastore.Page{Limit: 100000}
	if _, err := r.ReadTenant(t.Context(), tenant, func(tx datastore.TenantReadTx) error {
		var err error
		if rows.Subjects, _, err = tx.ListSubjects(t.Context(), "", all); err != nil {
			return err
		}
		if rows.Groups, _, err = tx.ListGroups(t.Context(), "", all); err != nil {
			return err
		}
		if rows.Roles, _, err = tx.ListRoles(t.Context(), all); err != nil {
			return err
		}
		rows.Bindings, _, err = tx.ListBindings(t.Context(), datastore.BindingFilter{}, all)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return rows
}

// checkSamePolicy fails when a refused write left any of the tenant's rows
// changed.
func checkSamePolicy(t *testing.T, before, after tenantRows) {
	t.Helper()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("a failed write changed the tenant's rows:\nbefore %+v\nafter  %+v", before, after)
	}
}

// mustInstance runs fn as an instance write and checks it as checkChange
// does.
func (f *fixture) mustInstance(t *testing.T, want uint64, fn func(datastore.InstanceTx) error) uint64 {
	t.Helper()
	before, n := f.instanceRevision(t), len(f.audits(t, ""))
	rev, err := f.s.WriteInstance(t.Context(), actor, fn)
	if err != nil {
		t.Fatal(err)
	}
	checkChange(t, before, want, rev, f.audits(t, "")[n:])
	return rev
}

// instanceErr runs fn as an instance write and checks it fails with want and
// changes nothing: not the revision, the audit log or any kind.
func (f *fixture) instanceErr(t *testing.T, want error, fn func(datastore.InstanceTx) error) {
	t.Helper()
	before, n, kinds := f.instanceRevision(t), len(f.audits(t, "")), f.kinds(t)
	if _, err := f.s.WriteInstance(t.Context(), actor, fn); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
	checkUnchanged(t, before, f.instanceRevision(t), n, len(f.audits(t, "")))
	if after := f.kinds(t); !reflect.DeepEqual(kinds, after) {
		t.Fatalf("a failed instance write changed the kinds:\nbefore %+v\nafter  %+v", kinds, after)
	}
}

// checkChange checks a write moved the revision from before by want, 1 for
// a change or 0 for a no-op, and left audit entries to match: none for a
// no-op, and for a change at least one, each at the new revision by actor.
func checkChange(t *testing.T, before, want, rev uint64, added []Audit) {
	t.Helper()
	if rev != before+want {
		t.Fatalf("revision went from %d to %d, want +%d", before, rev, want)
	}
	if (want == 0) != (len(added) == 0) {
		t.Fatalf("a +%d write left %d audit entries: %+v", want, len(added), added)
	}
	for _, a := range added {
		if a.Revision != rev || a.Actor != actor.ID {
			t.Errorf("audit entry %s at revision %d by %s, want %d by %s", a.Operation, a.Revision, a.Actor, rev, actor.ID)
		}
	}
}

func checkUnchanged(t *testing.T, revBefore, revAfter uint64, auditsBefore, auditsAfter int) {
	t.Helper()
	if revAfter != revBefore {
		t.Fatalf("a failed write moved the revision from %d to %d", revBefore, revAfter)
	}
	if auditsAfter != auditsBefore {
		t.Fatalf("a failed write left %d audit entries", auditsAfter-auditsBefore)
	}
}

func (f *fixture) revision(t *testing.T) uint64 {
	t.Helper()
	revs, err := f.s.Revisions(t.Context(), []string{f.tenant})
	if err != nil {
		t.Fatal(err)
	}
	return revs.Tenants[f.tenant]
}

func (f *fixture) instanceRevision(t *testing.T) uint64 {
	t.Helper()
	revs, err := f.s.Revisions(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return revs.Instance
}

// check answers a request against a freshly loaded snapshot.
func (f *fixture) check(t *testing.T, s engine.Subject, kind string, a engine.Action, resource string) engine.Decision {
	t.Helper()
	snap, err := f.s.LoadSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	d, err := snap.Check(engine.Request{Tenant: f.tenant, Subject: s, Kind: kind, Action: a, ResourceID: resource})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (f *fixture) loadTenant(t *testing.T) *engine.Tenant {
	t.Helper()
	tenant, err := f.s.LoadTenant(t.Context(), f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	return tenant
}

func (f *fixture) kinds(t *testing.T) map[string]engine.Kind {
	t.Helper()
	kinds, _, err := f.s.LoadKinds(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return kinds
}

func (f *fixture) addSubject(t *testing.T, id string) engine.Subject {
	t.Helper()
	s := user(id)
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		_, err := tx.AddSubject(t.Context(), datastore.SubjectSpec{Subject: s})
		return err
	})
	return s
}

func user(id string) engine.Subject { return engine.Subject{Type: engine.User, ID: id} }

func createRole(t *testing.T, spec datastore.RoleSpec) func(datastore.TenantTx) error {
	return func(tx datastore.TenantTx) error {
		_, err := tx.CreateRole(t.Context(), spec)
		return err
	}
}

func deleteRole(t *testing.T, name string) func(datastore.TenantTx) error {
	return func(tx datastore.TenantTx) error { return tx.DeleteRole(t.Context(), name) }
}

func createBinding(t *testing.T, spec datastore.BindingSpec) func(datastore.TenantTx) error {
	return func(tx datastore.TenantTx) error {
		_, err := tx.CreateBinding(t.Context(), spec)
		return err
	}
}

func testEnsureTenant(t *testing.T, f *fixture) {
	admin := user("first-admin")
	tenant := newTenantID()
	created, rev, err := f.s.EnsureTenant(t.Context(), tenant, &admin, actor)
	if err != nil || !created {
		t.Fatalf("EnsureTenant = %v, %v", created, err)
	}
	ops := map[string]int{}
	for _, a := range f.audits(t, tenant) {
		ops[a.Operation]++
	}
	if ops["group.create"] != 1 || ops["binding.create"] != 2 || ops["subject.create"] != 1 {
		t.Errorf("provisioning audit entries = %v", ops)
	}
	other := user("someone-else")
	created, again, err := f.s.EnsureTenant(t.Context(), tenant, &other, actor)
	if err != nil || created || again != rev {
		t.Fatalf("second EnsureTenant = %v, %d, %v; want a no-op at %d", created, again, err, rev)
	}
	// Ids are compared exactly: the same letters in lower case are a new tenant.
	if created, _, err := f.s.EnsureTenant(t.Context(), strings.ToLower(tenant), nil, actor); err != nil || !created {
		t.Errorf("EnsureTenant with the id in lower case = %v, %v; want a new tenant", created, err)
	}
	for _, id := range []string{"", "not valid", "a:b", "instance", strings.Repeat("x", 65)} {
		if _, _, err := f.s.EnsureTenant(t.Context(), id, nil, actor); !errors.Is(err, datastore.ErrInvalid) {
			t.Errorf("EnsureTenant(%q) = %v, want ErrInvalid", id, err)
		}
	}

	f.tenant = tenant
	if d := f.check(t, user("anyone"), f.kind("pipeline"), engine.Read, ""); !d.Allowed {
		t.Error("Everyone -> Viewer is missing: a new user cannot read")
	}
	if d := f.check(t, admin, f.kind("host"), engine.Update, "h1"); !d.Allowed {
		t.Error("the first admin is not Admin")
	}
	if _, ok := f.loadTenant(t).Subjects[other]; ok {
		t.Error("a second EnsureTenant saved another first admin")
	}
}

func testRevisionRule(t *testing.T, f *fixture) {
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		_, err := tx.CreateGroup(t.Context(), "data-eng")
		return err
	})

	// An error from fn rolls back the changes made before it.
	boom := errors.New("boom")
	f.wantErr(t, boom, func(tx datastore.TenantTx) error {
		if _, err := tx.CreateGroup(t.Context(), "platform"); err != nil {
			return err
		}
		return boom
	})
	for _, g := range f.loadTenant(t).Groups {
		if g.Name == "platform" {
			t.Error("a rolled-back group was saved")
		}
	}

	// A method's error fails the write even when fn ignores it.
	f.wantErr(t, datastore.ErrConflict, func(tx datastore.TenantTx) error {
		_, _ = tx.CreateGroup(t.Context(), "ops")
		_, _ = tx.CreateGroup(t.Context(), "data-eng")
		return nil
	})

	// Several changes in one write bump the revision once, and an empty
	// write changes nothing.
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		for _, name := range []string{"a", "b", "c"} {
			if _, err := tx.CreateGroup(t.Context(), name); err != nil {
				return err
			}
		}
		return nil
	})
	f.mustWrite(t, 0, func(datastore.TenantTx) error { return nil })

	// The audit entry names who acted, and the staff member acting as them.
	staff := datastore.Actor{ID: "user:derek", Impersonator: "staff:sam"}
	n := len(f.audits(t, f.tenant))
	if _, err := f.s.WriteTenant(t.Context(), f.tenant, staff, func(tx datastore.TenantTx) error {
		_, err := tx.CreateGroup(t.Context(), "impersonated")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.audits(t, f.tenant)[n:]; len(got) != 1 || got[0].Actor != staff.ID || got[0].Impersonator != staff.Impersonator {
		t.Errorf("an impersonated write was audited as %+v, want %+v", got, staff)
	}
	f.rev = f.revision(t)

	// Saving a just-in-time user bumps nothing.
	// Only the first save of a user reports it as new.
	for _, want := range []bool{true, false} {
		if saved, err := f.s.SaveJITSubject(t.Context(), f.tenant, user("newcomer")); err != nil || saved != want {
			t.Fatalf("SaveJITSubject = %v, %v, want %v", saved, err, want)
		}
	}
	if got := f.revision(t); got != f.rev {
		t.Errorf("SaveJITSubject moved the revision to %d", got)
	}
	if _, ok := f.loadTenant(t).Subjects[user("newcomer")]; !ok {
		t.Error("the just-in-time user was not saved")
	}
	if _, err := f.s.SaveJITSubject(t.Context(), f.tenant, engine.Subject{Type: engine.Service, ID: "svc"}); !errors.Is(err, datastore.ErrInvalid) {
		t.Errorf("SaveJITSubject(service) = %v, want ErrInvalid", err)
	}

	// Saving a user that exists changes nothing: a deactivated user stays
	// deactivated.
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		_, err := tx.SetSubjectActive(t.Context(), user("newcomer"), false)
		return err
	})
	if _, err := f.s.SaveJITSubject(t.Context(), f.tenant, user("newcomer")); err != nil {
		t.Fatal(err)
	}
	if rec := f.loadTenant(t).Subjects[user("newcomer")]; rec.Active {
		t.Error("saving a deactivated user again reactivated it")
	}
	if got := f.revision(t); got != f.rev {
		t.Errorf("saving an existing user moved the revision to %d", got)
	}
}

// Writers to one tenant run one at a time: n concurrent changes are n
// revisions, and n concurrent EnsureTenant calls create the tenant once.
func testConcurrentWrites(t *testing.T, f *fixture) {
	const n = 8
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			_, err := f.s.WriteTenant(t.Context(), f.tenant, actor, func(tx datastore.TenantTx) error {
				_, err := tx.CreateGroup(t.Context(), fmt.Sprintf("g%d", i))
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := f.revision(t); got != f.rev+n {
		t.Errorf("revision after %d concurrent writes = %d, want %d", n, got, f.rev+n)
	}

	tenant := newTenantID()
	var (
		mu      sync.Mutex
		created int
	)
	for range n {
		wg.Go(func() {
			ok, _, err := f.s.EnsureTenant(t.Context(), tenant, nil, actor)
			if err != nil {
				t.Error(err)
			}
			if ok {
				mu.Lock()
				created++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if created != 1 {
		t.Errorf("%d concurrent EnsureTenant calls created the tenant %d times", n, created)
	}
}

func testRoles(t *testing.T, f *fixture) {
	editor := datastore.RoleSpec{Name: "Pipeline editor", Permissions: []engine.Permission{
		{KindPattern: f.kind("pipeline"), Action: engine.Update},
	}}
	f.mustWrite(t, 1, createRole(t, editor))
	f.wantErr(t, datastore.ErrConflict, createRole(t, editor))
	f.wantErr(t, datastore.ErrConflict, createRole(t, datastore.RoleSpec{Name: "Admin"}))
	f.wantErr(t, datastore.ErrInvalid, createRole(t, datastore.RoleSpec{Name: ""}))
	f.wantErr(t, datastore.ErrInvalid, createRole(t, datastore.RoleSpec{Name: " padded"}))

	f.mustInstance(t, 1, func(tx datastore.InstanceTx) error { return tx.RetireKind(t.Context(), f.kind("run")) })
	for name, p := range map[string]engine.Permission{
		"an unknown kind":     {KindPattern: f.kind("nope"), Action: engine.Read},
		"an unknown domain":   {KindPattern: "nope.*", Action: engine.Read},
		"an admin-only kind":  {KindPattern: f.kind("host"), Action: engine.Read},
		"an unsupported verb": {KindPattern: f.kind("pipeline"), Action: engine.Use},
		"a retired kind":      {KindPattern: f.kind("run"), Action: engine.Read},
		"a latchkey kind":     {KindPattern: "latchkey.binding", Action: engine.Read},
		"a latchkey wildcard": {KindPattern: "latchkey.*", Action: engine.Read},
	} {
		t.Run(name, func(t *testing.T) {
			f.wantErr(t, datastore.ErrInvalid, createRole(t, datastore.RoleSpec{Name: "r", Permissions: []engine.Permission{p}}))
		})
	}

	// Built-in roles cannot change, and the built-in names are taken.
	f.wantErr(t, datastore.ErrReadOnly, deleteRole(t, "viewer"))
	f.wantErr(t, datastore.ErrReadOnly, func(tx datastore.TenantTx) error {
		_, err := tx.UpdateRole(t.Context(), "viewer", datastore.RoleSpec{}, "")
		return err
	})
	f.wantErr(t, datastore.ErrNotFound, deleteRole(t, "nope"))
}

func testRoleUpdates(t *testing.T, f *fixture) {
	editor := datastore.RoleSpec{Name: "Pipeline editor", Permissions: []engine.Permission{
		{KindPattern: f.kind("pipeline"), Action: engine.Update},
	}}
	f.mustWrite(t, 1, createRole(t, editor))
	// update replaces the role's permissions from a fresh read of it.
	update := func(name string, perms ...engine.Permission) func(datastore.TenantTx) error {
		return func(tx datastore.TenantTx) error {
			read, err := tx.GetRole(t.Context(), name)
			if err != nil {
				return err
			}
			_, err = tx.UpdateRole(t.Context(), name, datastore.RoleSpec{Permissions: perms}, read.ETag())
			return err
		}
	}

	// Update replaces the permissions; the same ones in any order, or
	// repeated, are a no-op.
	updated := []engine.Permission{
		{KindPattern: f.domain + ".*", Action: engine.Invoke},
		{KindPattern: f.kind("pipeline"), Action: engine.Update},
	}
	f.mustWrite(t, 1, update(editor.Name, updated...))
	f.mustWrite(t, 0, update(editor.Name, updated[1], updated[0], updated[1]))
	for _, r := range f.loadTenant(t).Roles {
		if !slices.Equal(r.Permissions, updated) {
			t.Errorf("permissions after update = %+v, want %+v", r.Permissions, updated)
		}
	}
	f.wantErr(t, datastore.ErrNotFound, update("nope", updated...))

	// An update is refused unless it carries the etag of the role as it is
	// now. Two edits made from one read: the first lands, and the second,
	// which would undo it unseen, does not.
	var read datastore.Role
	f.mustWrite(t, 0, func(tx datastore.TenantTx) error {
		var err error
		read, err = tx.GetRole(t.Context(), editor.Name)
		return err
	})
	edit := func(description, etag string, perms ...engine.Permission) func(datastore.TenantTx) error {
		return func(tx datastore.TenantTx) error {
			_, err := tx.UpdateRole(t.Context(), editor.Name, datastore.RoleSpec{Description: description, Permissions: perms}, etag)
			return err
		}
	}
	var first datastore.Role
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		var err error
		first, err = tx.UpdateRole(t.Context(), editor.Name, datastore.RoleSpec{Description: "first", Permissions: updated}, read.ETag())
		return err
	})
	if first.ETag() == read.ETag() {
		t.Error("a role's etag did not change with its description")
	}
	f.wantErr(t, datastore.ErrStale, edit("second", read.ETag(), updated[0]))
	f.wantErr(t, datastore.ErrInvalid, edit("second", "", updated[0]))
	// A stale etag is refused even for a change that would alter nothing.
	f.wantErr(t, datastore.ErrStale, edit("first", read.ETag(), updated...))
	// The etag the update returned is the role's now, and its permissions
	// count toward it, in any order.
	f.mustWrite(t, 1, edit("first", first.ETag(), updated[0]))
	narrowed := datastore.Role{Role: engine.Role{ID: first.ID, Permissions: updated[:1]}, Description: "first"}
	if narrowed.ETag() == first.ETag() {
		t.Error("a role's etag did not change with its permissions")
	}
	reordered := datastore.Role{Role: engine.Role{ID: first.ID, Permissions: []engine.Permission{updated[1], updated[0]}}, Description: "first"}
	if reordered.ETag() != first.ETag() {
		t.Error("a role's etag changed with the order of its permissions")
	}
	// No permissions read the same however a backend returns them.
	if none := (datastore.Role{Role: engine.Role{Permissions: []engine.Permission{}}}); none.ETag() != (datastore.Role{}).ETag() {
		t.Error("a role with no permissions has two etags")
	}
	f.mustWrite(t, 1, edit("", narrowed.ETag(), updated...))

	// A role with bindings cannot be deleted. A binding its role stops
	// granting on stays, and creating it again still returns it.
	derek := f.addSubject(t, "derek")
	onPipeline := datastore.BindingSpec{Role: editor.Name, MemberType: engine.MemberUser, MemberID: derek.ID, Kind: f.kind("pipeline"), ResourceID: "abc"}
	var b datastore.Binding
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		var err error
		b, err = tx.CreateBinding(t.Context(), onPipeline)
		return err
	})
	f.wantErr(t, datastore.ErrInUse, deleteRole(t, editor.Name))
	f.mustWrite(t, 1, update(editor.Name, engine.Permission{KindPattern: f.kind("pipeline"), Action: engine.Read}))
	f.mustWrite(t, 0, func(tx datastore.TenantTx) error {
		again, err := tx.CreateBinding(t.Context(), onPipeline)
		if err == nil && again.ID != b.ID {
			t.Errorf("a repeated create returned binding %s, want %s", again.ID, b.ID)
		}
		return err
	})
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		if err := tx.DeleteBinding(t.Context(), b.ID); err != nil {
			return err
		}
		return tx.DeleteRole(t.Context(), editor.Name)
	})
	f.wantErr(t, datastore.ErrNotFound, deleteRole(t, editor.Name))
}

// A role deleted and made again as it was is another role, so an edit begun
// on the first is refused on the second.
func testRoleRemade(t *testing.T, f *fixture) {
	spec := datastore.RoleSpec{Name: "Remade", Description: "as it was", Permissions: []engine.Permission{
		{KindPattern: f.kind("pipeline"), Action: engine.Read},
	}}
	var old, remade datastore.Role
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		var err error
		old, err = tx.CreateRole(t.Context(), spec)
		return err
	})
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		if err := tx.DeleteRole(t.Context(), spec.Name); err != nil {
			return err
		}
		var err error
		remade, err = tx.CreateRole(t.Context(), spec)
		return err
	})
	if remade.ETag() == old.ETag() {
		t.Error("a role made again has the etag of the one it replaced")
	}
	f.wantErr(t, datastore.ErrStale, func(tx datastore.TenantTx) error {
		_, err := tx.UpdateRole(t.Context(), spec.Name, datastore.RoleSpec{Description: "edited"}, old.ETag())
		return err
	})
}

func testBindings(t *testing.T, f *fixture) {
	derek := f.addSubject(t, "derek")
	onPipeline := datastore.BindingSpec{Role: "creator", MemberType: engine.MemberUser, MemberID: derek.ID, Kind: f.kind("pipeline"), ResourceID: "abc123"}
	onTenant := datastore.BindingSpec{Role: "viewer", MemberType: engine.MemberUser, MemberID: derek.ID}
	specs := []datastore.BindingSpec{onPipeline, onTenant}
	ids := make([]string, len(specs))
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		for i, spec := range specs {
			b, err := tx.CreateBinding(t.Context(), spec)
			if err != nil {
				return err
			}
			ids[i] = b.ID
		}
		return nil
	})
	if d := f.check(t, derek, f.kind("pipeline"), engine.Delete, "abc123"); !d.Allowed || d.BindingID != ids[0] {
		t.Errorf("the new binding does not grant: %+v", d)
	}

	// Creating them again returns them and changes nothing, at tenant scope
	// too, where the kind and resource are NULL.
	f.mustWrite(t, 0, func(tx datastore.TenantTx) error {
		for i, spec := range specs {
			b, err := tx.CreateBinding(t.Context(), spec)
			if err != nil {
				return err
			}
			if b.ID != ids[i] || b.Role != spec.Role {
				t.Errorf("a repeated create returned %+v, want binding %s", b, ids[i])
			}
		}
		return nil
	})

	spec := func(role string, memberType engine.MemberType, member, kind, resource string) datastore.BindingSpec {
		return datastore.BindingSpec{Role: role, MemberType: memberType, MemberID: member, Kind: kind, ResourceID: resource}
	}
	for name, c := range map[string]struct {
		spec datastore.BindingSpec
		want error
	}{
		"an unknown role":               {spec("nope", engine.MemberUser, derek.ID, "", ""), datastore.ErrNotFound},
		"an unknown member":             {spec("viewer", engine.MemberUser, "nobody", "", ""), datastore.ErrInvalid},
		"an unknown group":              {spec("viewer", engine.MemberGroup, uuid.NewString(), "", ""), datastore.ErrInvalid},
		"a group id that is not a UUID": {spec("viewer", engine.MemberGroup, "data-eng", "", ""), datastore.ErrInvalid},
		"an unknown kind":               {spec("creator", engine.MemberUser, derek.ID, f.kind("nope"), "x"), datastore.ErrInvalid},
		"a resource on a child kind":    {spec("creator", engine.MemberUser, derek.ID, f.kind("run"), "r1"), datastore.ErrInvalid},
		"a kind without a resource":     {spec("creator", engine.MemberUser, derek.ID, f.kind("pipeline"), ""), datastore.ErrInvalid},
		"a role with nothing to grant":  {spec("viewer", engine.MemberUser, derek.ID, f.kind("pipeline"), "abc123"), datastore.ErrInvalid},
		"creator on an admin-only kind": {spec("creator", engine.MemberUser, derek.ID, f.kind("host"), "h1"), datastore.ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) { f.wantErr(t, c.want, createBinding(t, c.spec)) })
	}

	// Only the domain's stored owner may purge, and a refused purge removes
	// nothing.
	for name, who := range map[string]engine.Subject{
		"another service":         {Type: engine.Service, ID: "someone-else"},
		"a user with the same id": {Type: engine.User, ID: f.domain},
	} {
		t.Run("purge by "+name, func(t *testing.T) {
			f.wantErr(t, datastore.ErrNotOwner, func(tx datastore.TenantTx) error {
				_, err := tx.PurgeResource(t.Context(), who, f.kind("pipeline"), "abc123")
				return err
			})
		})
	}
	f.wantErr(t, datastore.ErrNotOwner, func(tx datastore.TenantTx) error {
		_, err := tx.PurgeResource(t.Context(), f.owner(), "nodomain.pipeline", "abc123")
		return err
	})

	// Purging a deleted resource removes its bindings; purging again is a no-op.
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		n, err := tx.PurgeResource(t.Context(), f.owner(), f.kind("pipeline"), "abc123")
		if err == nil && n != 1 {
			t.Errorf("purged %d bindings, want 1", n)
		}
		return err
	})
	f.mustWrite(t, 0, func(tx datastore.TenantTx) error {
		_, err := tx.PurgeResource(t.Context(), f.owner(), f.kind("pipeline"), "abc123")
		return err
	})
	if d := f.check(t, derek, f.kind("pipeline"), engine.Delete, "abc123"); d.Allowed {
		t.Error("a purged binding still grants")
	}
	for _, id := range []string{ids[0], "not-a-uuid"} {
		f.wantErr(t, datastore.ErrNotFound, func(tx datastore.TenantTx) error { return tx.DeleteBinding(t.Context(), id) })
	}
}

func testGroups(t *testing.T, f *fixture) {
	derek := f.addSubject(t, "derek")
	var g datastore.Group
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		var err error
		if g, err = tx.CreateGroup(t.Context(), "data-eng"); err != nil {
			return err
		}
		_, err = tx.CreateGroup(t.Context(), "ops")
		return err
	})
	for _, name := range []string{"data-eng", "Everyone", "everyone"} {
		f.wantErr(t, datastore.ErrConflict, func(tx datastore.TenantTx) error {
			_, err := tx.CreateGroup(t.Context(), name)
			return err
		})
	}
	f.wantErr(t, datastore.ErrInvalid, func(tx datastore.TenantTx) error {
		_, err := tx.CreateGroup(t.Context(), "data-eng ")
		return err
	})
	rename := func(id, name string) func(datastore.TenantTx) error {
		return func(tx datastore.TenantTx) error {
			_, err := tx.RenameGroup(t.Context(), id, name)
			return err
		}
	}
	f.mustWrite(t, 1, rename(g.ID, "data"))
	f.mustWrite(t, 0, rename(g.ID, "data"))
	f.wantErr(t, datastore.ErrConflict, rename(g.ID, "ops"))

	var everyone string
	for id, group := range f.loadTenant(t).Groups {
		if group.Builtin {
			everyone = id
		}
	}
	f.wantErr(t, datastore.ErrReadOnly, rename(everyone, "everyone"))

	// Members: added once, skipped after; a missing subject fails the write.
	members := []engine.Subject{derek}
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error { return tx.AddMembers(t.Context(), g.ID, members) })
	f.mustWrite(t, 0, func(tx datastore.TenantTx) error { return tx.AddMembers(t.Context(), strings.ToUpper(g.ID), members) })
	other := f.addSubject(t, "other")
	f.wantErr(t, datastore.ErrNotFound, func(tx datastore.TenantTx) error {
		return tx.AddMembers(t.Context(), g.ID, []engine.Subject{other, user("nobody")})
	})
	if got := f.loadTenant(t).Memberships; len(got[other]) != 0 || len(got[derek]) != 1 || got[derek][0] != g.ID {
		t.Errorf("memberships = %v, want only derek in %s", got, g.ID)
	}
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error { return tx.RemoveMembers(t.Context(), g.ID, members) })
	f.mustWrite(t, 0, func(tx datastore.TenantTx) error { return tx.RemoveMembers(t.Context(), g.ID, members) })
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error { return tx.AddMembers(t.Context(), g.ID, members) })

	// A binding names the group by its canonical id, whatever the caller sent.
	var b datastore.Binding
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		var err error
		b, err = tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "creator", MemberType: engine.MemberGroup, MemberID: strings.ToUpper(g.ID)})
		return err
	})
	if b.MemberID != g.ID {
		t.Errorf("binding member = %s, want the canonical %s", b.MemberID, g.ID)
	}
	if d := f.check(t, derek, f.kind("pipeline"), engine.Update, "abc"); !d.Allowed {
		t.Error("a group binding does not grant to its member")
	}

	// A group with bindings cannot be deleted; without, its members go with it.
	f.wantErr(t, datastore.ErrInUse, func(tx datastore.TenantTx) error { return tx.DeleteGroup(t.Context(), strings.ToUpper(g.ID)) })
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		if err := tx.DeleteBinding(t.Context(), b.ID); err != nil {
			return err
		}
		return tx.DeleteGroup(t.Context(), g.ID)
	})
	f.wantErr(t, datastore.ErrNotFound, func(tx datastore.TenantTx) error { return tx.RemoveMembers(t.Context(), g.ID, members) })

	// Everyone is computed, so it takes no member writes and cannot go.
	f.wantErr(t, datastore.ErrReadOnly, func(tx datastore.TenantTx) error { return tx.AddMembers(t.Context(), everyone, members) })
	f.wantErr(t, datastore.ErrReadOnly, func(tx datastore.TenantTx) error { return tx.DeleteGroup(t.Context(), everyone) })
}

func testSubjects(t *testing.T, f *fixture) {
	derek := datastore.SubjectSpec{Subject: user("derek"), DisplayName: "Derek", Email: "derek@example.com"}
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		got, err := tx.AddSubject(t.Context(), derek)
		if err == nil && (got.Source != datastore.SubjectManual || !got.Active) {
			t.Errorf("added subject = %+v, want an active manual subject", got)
		}
		return err
	})
	add := func(spec datastore.SubjectSpec) func(datastore.TenantTx) error {
		return func(tx datastore.TenantTx) error {
			_, err := tx.AddSubject(t.Context(), spec)
			return err
		}
	}
	f.wantErr(t, datastore.ErrConflict, add(derek))
	f.wantErr(t, datastore.ErrInvalid, add(datastore.SubjectSpec{Subject: engine.Subject{Type: "robot", ID: "r"}}))
	f.wantErr(t, datastore.ErrInvalid, add(datastore.SubjectSpec{Subject: user("")}))

	setActive := func(s engine.Subject, active bool) func(datastore.TenantTx) error {
		return func(tx datastore.TenantTx) error {
			_, err := tx.SetSubjectActive(t.Context(), s, active)
			return err
		}
	}
	f.mustWrite(t, 1, setActive(derek.Subject, false))
	if d := f.check(t, derek.Subject, f.kind("pipeline"), engine.Read, ""); d.Allowed || d.Reason != engine.SubjectInactive {
		t.Errorf("an inactive subject was not denied: %+v", d)
	}
	f.mustWrite(t, 0, setActive(derek.Subject, false))
	f.mustWrite(t, 1, setActive(derek.Subject, true))
	f.wantErr(t, datastore.ErrNotFound, setActive(user("nobody"), false))

	update := func(spec datastore.SubjectSpec) func(datastore.TenantTx) error {
		return func(tx datastore.TenantTx) error {
			got, err := tx.UpdateSubject(t.Context(), spec)
			if err == nil && (got.DisplayName != spec.DisplayName || got.Email != spec.Email) {
				t.Errorf("UpdateSubject returned %+v, want %+v", got, spec)
			}
			return err
		}
	}
	// The name and email are replaced, an empty one cleared, and the source
	// and active flag kept.
	renamed := datastore.SubjectSpec{Subject: derek.Subject, DisplayName: "Derek Shaw"}
	n := f.auditCount(t)
	f.mustWrite(t, 1, update(renamed))
	wantSubject(t, f, datastore.Subject{
		SubjectRecord: engine.SubjectRecord{Subject: derek.Subject, Active: true},
		Source:        datastore.SubjectManual, DisplayName: "Derek Shaw",
	})
	if got := f.newAudits(t, n); len(got) != 1 || got[0].Operation != "subject.update" ||
		!strings.Contains(string(got[0].Before), `"derek@example.com"`) || !strings.Contains(string(got[0].After), `"Derek Shaw"`) {
		t.Errorf("an update audited %+v, want one subject.update from the old name and email to the new", got)
	}
	f.mustWrite(t, 0, update(renamed))
	f.wantErr(t, datastore.ErrNotFound, update(datastore.SubjectSpec{Subject: user("nobody"), DisplayName: "Nobody"}))

	// A user saved the first time it was checked can be named too, and stays
	// just in time.
	if _, err := f.s.SaveJITSubject(t.Context(), f.tenant, user("jit")); err != nil {
		t.Fatal(err)
	}
	f.rev = f.revision(t)
	f.mustWrite(t, 1, update(datastore.SubjectSpec{Subject: user("jit"), DisplayName: "Jit", Email: "jit@example.com"}))
	wantSubject(t, f, datastore.Subject{
		SubjectRecord: engine.SubjectRecord{Subject: user("jit"), Active: true},
		Source:        datastore.SubjectJIT, DisplayName: "Jit", Email: "jit@example.com",
	})
}

// Every tenant write sees only its own tenant's rows: another tenant's
// roles, groups and bindings are not found, and stay as they were.
func testTenantIsolation(t *testing.T, f *fixture) {
	derek := f.addSubject(t, "derek")
	other := newFixture(t, f.s, f.audits)
	var (
		group   datastore.Group
		binding datastore.Binding
	)
	other.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		if _, err := tx.CreateRole(t.Context(), datastore.RoleSpec{Name: "theirs"}); err != nil {
			return err
		}
		var err error
		if group, err = tx.CreateGroup(t.Context(), "theirs"); err != nil {
			return err
		}
		binding, err = tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "viewer", MemberType: engine.MemberGroup, MemberID: group.ID})
		return err
	})

	for name, c := range map[string]struct {
		fn   func(datastore.TenantTx) error
		want error
	}{
		"bind their role":   {createBinding(t, datastore.BindingSpec{Role: "theirs", MemberType: engine.MemberUser, MemberID: derek.ID}), datastore.ErrNotFound},
		"bind their group":  {createBinding(t, datastore.BindingSpec{Role: "viewer", MemberType: engine.MemberGroup, MemberID: group.ID}), datastore.ErrInvalid},
		"delete their role": {deleteRole(t, "theirs"), datastore.ErrNotFound},
		"update their role": {func(tx datastore.TenantTx) error {
			_, err := tx.UpdateRole(t.Context(), "theirs", datastore.RoleSpec{}, "")
			return err
		}, datastore.ErrNotFound},
		"delete their binding": {func(tx datastore.TenantTx) error { return tx.DeleteBinding(t.Context(), binding.ID) }, datastore.ErrNotFound},
		"rename their group": {func(tx datastore.TenantTx) error {
			_, err := tx.RenameGroup(t.Context(), group.ID, "mine")
			return err
		}, datastore.ErrNotFound},
		"delete their group": {func(tx datastore.TenantTx) error { return tx.DeleteGroup(t.Context(), group.ID) }, datastore.ErrNotFound},
		"join their group": {func(tx datastore.TenantTx) error {
			return tx.AddMembers(t.Context(), group.ID, []engine.Subject{derek})
		}, datastore.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) { f.wantErr(t, c.want, c.fn) })
	}

	theirs := other.loadTenant(t)
	if len(theirs.Roles) != 1 || theirs.Groups[group.ID].Name != "theirs" || len(theirs.Memberships) != 0 {
		t.Errorf("the other tenant changed: %+v", theirs)
	}
	if got := other.revision(t); got != other.rev {
		t.Errorf("the other tenant's revision moved from %d to %d", other.rev, got)
	}
}

func testUnprovisioned(t *testing.T, f *fixture) {
	for _, id := range []string{newTenantID(), "acme", "not valid"} {
		_, err := f.s.WriteTenant(t.Context(), id, actor, func(datastore.TenantTx) error { return nil })
		if !errors.Is(err, datastore.ErrTenantNotProvisioned) {
			t.Errorf("WriteTenant(%q) = %v, want ErrTenantNotProvisioned", id, err)
		}
		if _, err := f.s.SaveJITSubject(t.Context(), id, user("x")); !errors.Is(err, datastore.ErrTenantNotProvisioned) {
			t.Errorf("SaveJITSubject(%q) = %v, want ErrTenantNotProvisioned", id, err)
		}
	}
}

// push registers spec for the fixture's domain, unless spec names another,
// and checks it as mustInstance does.
func (f *fixture) push(t *testing.T, want uint64, spec datastore.DomainSpec) (changed bool, newest string) {
	t.Helper()
	spec.Name = cmp.Or(spec.Name, f.domain)
	var changes []datastore.Change
	rev := f.mustInstance(t, want, func(tx datastore.InstanceTx) error {
		var err error
		if changed, newest, err = tx.RegisterDomain(t.Context(), spec); err != nil {
			return err
		}
		changes, err = tx.Changes()
		return err
	})
	f.wantAudited(t, want, rev, changes)
	return changed, newest
}

// wantAudited checks changes, what a transaction's Changes returned, are
// the audit entries its commit wrote at rev, in order, and none when the
// write changed nothing.
func (f *fixture) wantAudited(t *testing.T, want, rev uint64, changes []datastore.Change) {
	t.Helper()
	if want == 0 {
		if len(changes) != 0 {
			t.Fatalf("a write that changed nothing reports changes %+v", changes)
		}
		return
	}
	entries, _, err := f.s.ListInstanceAudit(t.Context(), datastore.AuditFilter{}, datastore.Page{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var wrote []datastore.AuditEntry
	for _, e := range entries {
		if e.Revision == rev {
			wrote = append(wrote, e)
		}
	}
	slices.Reverse(wrote) // the log reads newest first
	if len(changes) != len(wrote) {
		t.Fatalf("Changes has %d entries, the commit wrote %d", len(changes), len(wrote))
	}
	for i, c := range changes {
		w := wrote[i]
		if c.Operation != w.Operation || !sameJSON(t, c.Before, w.Before) || !sameJSON(t, c.After, w.After) {
			t.Errorf("change %d = %s %s -> %s, the commit wrote %s %s -> %s", i, c.Operation, c.Before, c.After, w.Operation, w.Before, w.After)
		}
	}
}

// sameJSON reports whether a and b hold the same JSON value, or both none.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(x, y)
}

// pushErr checks registering spec fails with want and changes nothing.
func (f *fixture) pushErr(t *testing.T, want error, spec datastore.DomainSpec) {
	t.Helper()
	spec.Name = cmp.Or(spec.Name, f.domain)
	f.instanceErr(t, want, func(tx datastore.InstanceTx) error {
		_, _, err := tx.RegisterDomain(t.Context(), spec)
		return err
	})
}
