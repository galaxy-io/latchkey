// Package storetest is the suite every datastore backend must pass. A
// backend's tests seed the data a check names, in their own SQL, and call it.
package storetest

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Ids in the worked example's fixture, testdata/worked_example.sql in each
// backend: the policy from docs/pages/guides/concepts/overview.mdx, the same
// as the engine's test fixture, plus cases for each rule in the Reader
// contract.
const (
	Acme          = "aaaaaaaa-0000-0000-0000-000000000001"
	Globex        = "org_01HGLOBEX0000000000000000"        // tenant ids are opaque, not only UUIDs
	Unprovisioned = "aaaaaaaa-0000-0000-0000-000000000003" // rows, but no revision row
	Unknown       = "aaaaaaaa-0000-0000-0000-00000000ffff" // no rows at all

	viewerAll      = "bbbbbbbb-0000-0000-0000-000000000001" // Everyone -> Viewer
	derekEdits     = "bbbbbbbb-0000-0000-0000-000000000002" // Derek edits pipeline abc123
	creatorDataEng = "bbbbbbbb-0000-0000-0000-000000000005" // created before ...04
	editorRole     = "cccccccc-0000-0000-0000-000000000001" // Pipeline editor

	allMembers = "99999999-0000-0000-0000-000000000001"
	dataEng    = "99999999-0000-0000-0000-000000000002"
	eng        = "99999999-0000-0000-0000-000000000007" // a live directory group
)

var (
	derek      = engine.Subject{Type: engine.User, ID: "derek"}
	rickastley = engine.Subject{Type: engine.User, ID: "rickastley"}
	former     = engine.Subject{Type: engine.User, ID: "former"}
	ci         = engine.Subject{Type: engine.Service, ID: "ci-deployer"}
)

// WorkedExample checks that the worked example, once stored, reads back
// through r by every rule in the Reader contract, and gets the same answers
// from the engine as its own fixture.
func WorkedExample(t *testing.T, r datastore.Reader) {
	t.Helper()
	snap, err := r.LoadSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	acme, ok := snap.Tenants[Acme]
	if !ok {
		t.Fatalf("acme missing from the snapshot; tenants: %v", snap.Tenants)
	}
	if snap.InstanceRevision != 9 || acme.Revision != 42 || snap.Tenants[Globex] == nil || snap.Tenants[Globex].Revision != 7 {
		t.Fatalf("revisions: instance %d, acme %d, globex %+v", snap.InstanceRevision, acme.Revision, snap.Tenants[Globex])
	}
	if _, ok := snap.Tenants[Unprovisioned]; ok || len(snap.Tenants) != 2 {
		t.Errorf("tenants = %d; the unprovisioned tenant's rows must not load", len(snap.Tenants))
	}

	t.Run("kinds", func(t *testing.T) { checkKinds(t, snap) })
	t.Run("checks", func(t *testing.T) { checkDecisions(t, snap) })
	t.Run("load tenant", func(t *testing.T) { checkLoadTenant(t, r, acme) })
	t.Run("revisions", func(t *testing.T) { checkRevisions(t, r) })
}

func checkKinds(t *testing.T, snap *engine.Snapshot) {
	if k := snap.Kinds["filament.legacy"]; !k.Retired {
		t.Error("retired kind not marked retired")
	}
	if k := snap.Kinds["filament.run"]; k.ParentKind != "filament.pipeline" || k.ResourceScoped {
		t.Errorf("filament.run = %+v", k)
	}
	if k := snap.Kinds["filament.host"]; !k.AdminOnly || !k.Supports(engine.Update) {
		t.Errorf("filament.host = %+v", k)
	}
}

func checkDecisions(t *testing.T, snap *engine.Snapshot) {
	pipeline := func(s engine.Subject, a engine.Action, id string) engine.Request {
		return engine.Request{Tenant: Acme, Subject: s, Kind: "filament.pipeline", Action: a, ResourceID: id}
	}
	cases := []struct {
		name    string
		req     engine.Request
		allowed bool
		binding string
		reason  engine.DenyReason
	}{
		{"derek updates abc123", pipeline(derek, engine.Update, "abc123"), true, derekEdits, engine.NotDenied},
		{"derek runs abc123", pipeline(derek, engine.Invoke, "abc123"), true, derekEdits, engine.NotDenied},
		{"derek reads through Everyone", pipeline(derek, engine.Read, ""), true, viewerAll, engine.NotDenied},
		{"a deleted group grants nothing", pipeline(derek, engine.Delete, "abc123"), false, "", engine.NoBinding},
		{"derek cannot update def456", pipeline(derek, engine.Update, "def456"), false, "", engine.NoBinding},
		{"the earliest created grant is reported", pipeline(rickastley, engine.Update, "xyz"), true, creatorDataEng, engine.NotDenied},
		{"inactive subjects are denied", pipeline(former, engine.Read, ""), false, "", engine.SubjectInactive},
		{"services are not in Everyone", pipeline(ci, engine.Read, ""), false, "", engine.NoBinding},
		{"admin-only kinds stay closed", engine.Request{Tenant: Acme, Subject: derek, Kind: "filament.host", Action: engine.Read}, false, "", engine.NoBinding},
		{"acme's bindings stay in acme", engine.Request{Tenant: Globex, Subject: derek, Kind: "filament.pipeline", Action: engine.Update, ResourceID: "abc123"}, false, "", engine.NoBinding},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, err := snap.Check(c.req)
			if err != nil {
				t.Fatal(err)
			}
			if d.Allowed != c.allowed || d.BindingID != c.binding || d.Reason != c.reason {
				t.Errorf("got allowed=%v binding=%q reason=%v, want allowed=%v binding=%q reason=%v",
					d.Allowed, d.BindingID, d.Reason, c.allowed, c.binding, c.reason)
			}
		})
	}
}

func checkLoadTenant(t *testing.T, r datastore.Reader, fromSnapshot *engine.Tenant) {
	ctx := t.Context()
	tenant, err := r.LoadTenant(ctx, Acme)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tenant, fromSnapshot) {
		t.Errorf("LoadTenant(acme) differs from the full snapshot's acme:\n got %+v\nwant %+v", tenant, fromSnapshot)
	}
	if len(tenant.Bindings) != 5 {
		t.Errorf("acme has %d bindings, want 5", len(tenant.Bindings))
	}
	// The fixture inserts these out of order, so only the contract's fixed
	// order passes.
	wantGroups := []string{"99999999-0000-0000-0000-000000000002", "99999999-0000-0000-0000-000000000006"}
	if got := tenant.Memberships[rickastley]; !reflect.DeepEqual(got, wantGroups) {
		t.Errorf("rickastley's groups = %v, want %v", got, wantGroups)
	}
	wantPerms := []engine.Permission{
		{KindPattern: "filament.pipeline", Action: engine.Invoke},
		{KindPattern: "filament.pipeline", Action: engine.Update},
	}
	if got := tenant.Roles[editorRole].Permissions; !reflect.DeepEqual(got, wantPerms) {
		t.Errorf("editor permissions = %v, want %v", got, wantPerms)
	}
	checkRecords(t, tenant)
	// Ids are compared exactly, so another spelling is another tenant.
	for _, id := range []string{Unprovisioned, Unknown, strings.ToUpper(Acme), strings.ToLower(Globex), "acme", "", "not valid"} {
		if _, err := r.LoadTenant(ctx, id); !errors.Is(err, datastore.ErrTenantNotProvisioned) {
			t.Errorf("LoadTenant(%q) = %v, want ErrTenantNotProvisioned", id, err)
		}
	}
}

// checkRecords checks the snapshot carries what the management API reads
// from it: subjects' sources and profiles, groups' sources and external ids,
// and who made each binding and when.
func checkRecords(t *testing.T, tenant *engine.Tenant) {
	wantDerek := engine.SubjectRecord{Subject: derek, Active: true, Source: engine.SubjectManual, DisplayName: "Derek", Email: "derek@example.com"}
	if got := tenant.Subjects[derek]; got != wantDerek {
		t.Errorf("derek = %+v, want %+v", got, wantDerek)
	}
	if got := tenant.Subjects[ci]; got.Source != engine.SubjectDirectory || got.DisplayName != "" {
		t.Errorf("ci-deployer = %+v, want a directory subject with no display name", got)
	}
	wantGroups := map[string]engine.Group{
		allMembers: {ID: allMembers, Name: "Everyone", Source: engine.GroupBuiltin},
		dataEng:    {ID: dataEng, Name: "data-eng", Source: engine.GroupManual},
		eng:        {ID: eng, Name: "eng", Source: engine.GroupDirectory, ExternalID: "x2"},
	}
	for id, want := range wantGroups {
		if got := tenant.Groups[id]; got != want {
			t.Errorf("group %s = %+v, want %+v", id, got, want)
		}
	}
	if g, ok := tenant.AllMembers(); !ok || g.ID != allMembers || !g.Builtin() {
		t.Errorf("Everyone = %+v, %v", g, ok)
	}
	created := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	i := slices.IndexFunc(tenant.Bindings, func(b engine.Binding) bool { return b.ID == derekEdits })
	if i < 0 {
		t.Fatalf("binding %s did not load", derekEdits)
	}
	if b := tenant.Bindings[i]; b.CreatedBy != "test" || !b.CreatedAt.Equal(created) {
		t.Errorf("derek's binding was made by %q at %v, want test at %v", b.CreatedBy, b.CreatedAt, created)
	}
}

func checkRevisions(t *testing.T, r datastore.Reader) {
	ctx := t.Context()
	revs, err := r.Revisions(ctx, []string{Acme, Globex, strings.ToUpper(Acme), Unprovisioned, Unknown, "acme", "", "not valid"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]uint64{Acme: 42, Globex: 7}
	if revs.Instance != 9 || !reflect.DeepEqual(revs.Tenants, want) {
		t.Errorf("Revisions = %+v, want instance 9 and %v", revs, want)
	}
	kinds, inst, err := r.LoadKinds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if inst != 9 || len(kinds) != 5 {
		t.Errorf("LoadKinds = %d kinds at %d, want 5 at 9", len(kinds), inst)
	}
}
