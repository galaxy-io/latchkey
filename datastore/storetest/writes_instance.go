package storetest

import (
	"encoding/json"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

func testDomains(t *testing.T, f *fixture) {
	rw := []engine.Action{engine.Read, engine.Update}
	pipeline := engine.Kind{Name: f.kind("pipeline"), Actions: rw, ResourceScoped: true}
	queue := engine.Kind{Name: f.kind("queue"), Actions: rw, ResourceScoped: true}

	// An unchanged push, even one listing fewer kinds and actions, changes
	// nothing: pushes are additive.
	if changed, newest := f.push(t, 0, datastore.DomainSpec{Version: "1.0.0", Kinds: []engine.Kind{pipeline}}); changed || newest != "v1.0.0" {
		t.Errorf("an unchanged push = %v, %q; want a no-op at v1.0.0", changed, newest)
	}
	if !f.kinds(t)[f.kind("pipeline")].Supports(engine.Invoke) {
		t.Error("a push without an action removed it")
	}
	// A newer version alone is saved without a change.
	if changed, newest := f.push(t, 0, datastore.DomainSpec{Version: "v1.0.1"}); changed || newest != "v1.0.1" {
		t.Errorf("a version-only push = %v, %q; want v1.0.1 and no change", changed, newest)
	}
	if _, newest := f.push(t, 0, datastore.DomainSpec{Version: "v1.0.0"}); newest != "v1.0.1" {
		t.Errorf("after a version-only push, newest = %q, want v1.0.1 saved", newest)
	}
	if changed, newest := f.push(t, 1, datastore.DomainSpec{Version: "v1.1.0", Kinds: []engine.Kind{pipeline, queue}}); !changed || newest != "v1.1.0" {
		t.Errorf("a new kind = %v, %q; want a change at v1.1.0", changed, newest)
	}
	late := engine.Kind{Name: f.kind("late"), Actions: rw}
	if changed, newest := f.push(t, 0, datastore.DomainSpec{Version: "v1.0.5", Kinds: []engine.Kind{late}}); changed || newest != "v1.1.0" {
		t.Errorf("an older push = %v, %q; want it ignored with v1.1.0 newest", changed, newest)
	}

	// A failed retire comes after its push saved the new kind, which must
	// roll back.
	newKind := engine.Kind{Name: f.kind("new"), Actions: rw}
	for name, c := range map[string]struct {
		spec datastore.DomainSpec
		want error
	}{
		"an unowned domain":            {datastore.DomainSpec{Name: "unowned", Version: "v1.0.0"}, datastore.ErrNotFound},
		"a bad version":                {datastore.DomainSpec{Version: "latest"}, datastore.ErrInvalid},
		"a kind outside the domain":    {datastore.DomainSpec{Version: "v1.2.0", Kinds: []engine.Kind{{Name: "other.thing", Actions: rw}}}, datastore.ErrInvalid},
		"a kind pushed twice":          {datastore.DomainSpec{Version: "v1.2.0", Kinds: []engine.Kind{queue, queue}}, datastore.ErrInvalid},
		"a kind pushed and retired":    {datastore.DomainSpec{Version: "v1.2.0", Kinds: []engine.Kind{queue}, RetiredKinds: []string{queue.Name}}, datastore.ErrInvalid},
		"an action pushed and retired": {datastore.DomainSpec{Version: "v1.2.0", Kinds: []engine.Kind{queue}, RetiredActions: map[string][]engine.Action{queue.Name: {engine.Update}}}, datastore.ErrInvalid},
		"a failed retire":              {datastore.DomainSpec{Version: "v1.2.0", Kinds: []engine.Kind{newKind}, RetiredKinds: []string{"other.thing"}}, datastore.ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) { f.pushErr(t, c.want, c.spec) })
	}
	if _, ok := f.kinds(t)[newKind.Name]; ok {
		t.Error("a failed push saved a kind")
	}

	// Owners: the same owner is a no-op, a new one a change.
	setOwner := func(id string) func(datastore.InstanceTx) error {
		return func(tx datastore.InstanceTx) error {
			return tx.SetDomainOwners(t.Context(), map[string]engine.Subject{f.domain: {Type: engine.Service, ID: id}})
		}
	}
	f.mustInstance(t, 0, setOwner(f.domain))
	f.mustInstance(t, 1, setOwner("new-owner"))
	f.mustInstance(t, 0, func(datastore.InstanceTx) error { return nil })
}

func testKindParents(t *testing.T, f *fixture) {
	read := []engine.Action{engine.Read}

	// Children may be pushed before their parents, at any depth.
	f.push(t, 1, datastore.DomainSpec{Version: "v1.1.0", Kinds: []engine.Kind{
		{Name: f.kind("step"), Actions: read, ParentKind: f.kind("job")},
		{Name: f.kind("job"), Actions: read, ParentKind: f.kind("flow")},
		{Name: f.kind("flow"), Actions: read, ResourceScoped: true},
	}})
	if k := f.kinds(t)[f.kind("step")]; k.ParentKind != f.kind("job") {
		t.Errorf("step's parent = %q, want job", k.ParentKind)
	}
	for name, k := range map[string]engine.Kind{
		"an unknown parent":          {Name: f.kind("a"), Actions: read, ParentKind: f.kind("missing")},
		"its own parent":             {Name: f.kind("a"), Actions: read, ParentKind: f.kind("a")},
		"a resource-scoped child":    {Name: f.kind("a"), Actions: read, ParentKind: f.kind("flow"), ResourceScoped: true},
		"no actions":                 {Name: f.kind("a")},
		"an action outside the list": {Name: f.kind("a"), Actions: []engine.Action{"fly"}},
	} {
		t.Run(name, func(t *testing.T) {
			f.pushErr(t, datastore.ErrInvalid, datastore.DomainSpec{Version: "v1.2.0", Kinds: []engine.Kind{k}})
		})
	}
	f.pushErr(t, datastore.ErrInvalid, datastore.DomainSpec{Version: "v1.2.0", Kinds: []engine.Kind{
		{Name: f.kind("x"), Actions: read, ParentKind: f.kind("y")},
		{Name: f.kind("y"), Actions: read, ParentKind: f.kind("x")},
	}})
}

// A push retires an action only while no custom role names it, and a kind
// only while no role or binding names it. The operator's RetireKind skips
// both checks.
func testRetiring(t *testing.T, f *fixture) {
	f.mustWrite(t, 1, createRole(t, datastore.RoleSpec{Name: "runner", Permissions: []engine.Permission{
		{KindPattern: f.kind("pipeline"), Action: engine.Invoke},
		{KindPattern: f.domain + ".*", Action: engine.Delete},
	}}))
	retire := func(kind string, actions ...engine.Action) datastore.DomainSpec {
		return datastore.DomainSpec{Version: "v1.1.0", RetiredActions: map[string][]engine.Action{kind: actions}}
	}
	f.pushErr(t, datastore.ErrInUse, retire(f.kind("pipeline"), engine.Invoke))
	f.push(t, 1, retire(f.kind("pipeline"), engine.Create, engine.Delete))
	if k := f.kinds(t)[f.kind("pipeline")]; k.Supports(engine.Create) || k.Supports(engine.Delete) || !k.Supports(engine.Invoke) {
		t.Errorf("pipeline actions after retiring create and delete = %v", k.Actions)
	}
	f.pushErr(t, datastore.ErrInvalid, retire(f.kind("host"), engine.Read, engine.Update))
	f.pushErr(t, datastore.ErrInvalid, retire("other.thing", engine.Read))
	for _, name := range []string{f.domain + ".Bad", f.domain + ".", f.domain + ".a.b"} {
		f.pushErr(t, datastore.ErrInvalid, retire(name, engine.Read))
		f.pushErr(t, datastore.ErrInvalid, datastore.DomainSpec{Version: "v1.1.0", RetiredKinds: []string{name}})
	}

	// A kind this store never saw, as on a fresh install, retires as a no-op,
	// so a product that once retired it still registers.
	f.push(t, 0, retire(f.kind("never"), engine.Read))
	f.push(t, 0, datastore.DomainSpec{Version: "v1.1.0", RetiredKinds: []string{f.kind("never")}})
	if _, ok := f.kinds(t)[f.kind("never")]; ok {
		t.Error("retiring an unknown kind created it")
	}

	retireKind := func(kind string) datastore.DomainSpec {
		return datastore.DomainSpec{Version: "v1.1.0", RetiredKinds: []string{kind}}
	}
	f.pushErr(t, datastore.ErrInUse, retireKind(f.kind("pipeline")))
	f.push(t, 1, retireKind(f.kind("run")))
	f.push(t, 0, retireKind(f.kind("run")))

	// The operator's override, undone by restore; each is a no-op the
	// second time.
	setRetired := func(kind string, retired bool) func(datastore.InstanceTx) error {
		return func(tx datastore.InstanceTx) error {
			if retired {
				return tx.RetireKind(t.Context(), kind)
			}
			return tx.RestoreKind(t.Context(), kind)
		}
	}
	f.mustInstance(t, 1, setRetired(f.kind("pipeline"), true))
	f.mustInstance(t, 0, setRetired(f.kind("pipeline"), true))
	if !f.kinds(t)[f.kind("pipeline")].Retired {
		t.Error("RetireKind did not retire")
	}
	f.mustInstance(t, 1, setRetired(f.kind("pipeline"), false))
	f.mustInstance(t, 0, setRetired(f.kind("pipeline"), false))
	if f.kinds(t)[f.kind("pipeline")].Retired {
		t.Error("RestoreKind did not restore")
	}
	f.instanceErr(t, datastore.ErrNotFound, setRetired(f.kind("nope"), true))
}

// A kind cannot stop being resource scoped while resource bindings use it.
func testUnscoping(t *testing.T, f *fixture) {
	flow := engine.Kind{Name: f.kind("flow"), Actions: []engine.Action{engine.Read, engine.Update}, ResourceScoped: true}
	f.push(t, 1, datastore.DomainSpec{Version: "v1.1.0", Kinds: []engine.Kind{flow}})
	derek := f.addSubject(t, "derek")
	f.mustWrite(t, 1, createBinding(t, datastore.BindingSpec{
		Role: "creator", MemberType: engine.MemberUser, MemberID: derek.ID, Kind: flow.Name, ResourceID: "f1",
	}))
	flow.ResourceScoped = false
	f.pushErr(t, datastore.ErrInUse, datastore.DomainSpec{Version: "v1.2.0", Kinds: []engine.Kind{flow}})
}

// The Postgres role an embedding product purges with is recorded once and
// audited, cleared by an empty role, and refused for a domain with no owner
// or a role with blank edges.
func testDBRoles(t *testing.T, f *fixture) {
	set := func(domain, role string) func(datastore.InstanceTx) error {
		return func(tx datastore.InstanceTx) error { return tx.SetDomainDBRole(t.Context(), domain, role) }
	}
	f.mustInstance(t, 1, set(f.domain, "product_app"))
	f.wantDBRoleAudit(t, "product_app")
	f.mustInstance(t, 0, set(f.domain, "product_app"))
	f.mustInstance(t, 1, set(f.domain, ""))
	f.wantDBRoleAudit(t, "")
	f.mustInstance(t, 0, set(f.domain, ""))

	f.instanceErr(t, datastore.ErrNotFound, set(f.domain+"x", "product_app"))
	f.instanceErr(t, datastore.ErrInvalid, set(f.domain, " product_app"))

	// A role purges for one domain only.
	other := f.domain + "y"
	f.mustInstance(t, 1, func(tx datastore.InstanceTx) error {
		return tx.SetDomainOwners(t.Context(), map[string]engine.Subject{other: f.owner()})
	})
	f.mustInstance(t, 1, set(f.domain, "product_app"))
	f.instanceErr(t, datastore.ErrConflict, set(other, "product_app"))
}

// wantDBRoleAudit checks the newest domain.db_role entry for the fixture's
// domain records role.
func (f *fixture) wantDBRoleAudit(t *testing.T, role string) {
	t.Helper()
	entries, _, err := f.s.ListInstanceAudit(t.Context(), datastore.AuditFilter{Entity: "domain"}, datastore.Page{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries { // newest first
		var after struct {
			Name   string `json:"name"`
			DBRole string `json:"db_role"`
		}
		if e.Operation != "domain.db_role" || json.Unmarshal(e.After, &after) != nil || after.Name != f.domain {
			continue
		}
		if after.DBRole != role {
			t.Errorf("db_role after = %q, want %q", after.DBRole, role)
		}
		return
	}
	t.Fatal("no domain.db_role entry")
}
