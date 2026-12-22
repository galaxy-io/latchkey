package storetest

import (
	"errors"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// A new tenant's starting groups grant their roles to whoever the directory
// then adds, and are left alone once the tenant exists.
func testStartingGroups(t *testing.T, f *fixture) {
	groups := []datastore.StartingGroup{{ExternalID: "admins", Role: "admin"}, {ExternalID: "members", Role: "creator"}}
	f.tenant = newTenantID()
	if created, _, err := f.s.EnsureTenant(t.Context(), f.tenant, nil, actor, groups...); err != nil || !created {
		t.Fatalf("EnsureTenant = %v, %v", created, err)
	}
	ops := map[string]int{}
	for _, a := range f.audits(t, f.tenant) {
		ops[a.Operation]++
	}
	if ops["group.create"] != 3 || ops["binding.create"] != 3 {
		t.Errorf("provisioning audit entries = %v, want Everyone and both groups, each bound", ops)
	}

	if g := f.mustDirGroup(t, "members"); g.Name != "members" {
		t.Errorf("the group is named %q, want its external id until the directory names it", g.Name)
	}

	// Version 1 is the first change a directory can send.
	founder, member, viewer := user("founder"), user("member"), user("viewer")
	if _, err := f.s.WriteDirectory(t.Context(), f.tenant, actor, func(tx datastore.DirectoryTx) error {
		for _, s := range []engine.Subject{founder, member, viewer} {
			if _, err := tx.UpsertSubject(t.Context(), datastore.SubjectSpec{Subject: s}, true, 1); err != nil {
				return err
			}
		}
		if _, err := tx.AddMember(t.Context(), "admins", founder, 1); err != nil {
			return err
		}
		_, err := tx.AddMember(t.Context(), "members", member, 1)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	pipeline, adminOnly := f.kind("pipeline"), f.kind("host")
	for _, tc := range []struct {
		who                     engine.Subject
		creates, managesAsAdmin bool
	}{
		{founder, true, true},
		{member, true, false},
		{viewer, false, false},
	} {
		if d := f.check(t, tc.who, pipeline, engine.Read, ""); !d.Allowed {
			t.Errorf("%s cannot read", tc.who)
		}
		if d := f.check(t, tc.who, pipeline, engine.Create, ""); d.Allowed != tc.creates {
			t.Errorf("%s creates = %v, want %v", tc.who, d.Allowed, tc.creates)
		}
		if d := f.check(t, tc.who, adminOnly, engine.Update, "h1"); d.Allowed != tc.managesAsAdmin {
			t.Errorf("%s updates an admin only kind = %v, want %v", tc.who, d.Allowed, tc.managesAsAdmin)
		}
	}

	// An Admin who takes the members' role away keeps it that way.
	members := f.mustDirGroup(t, "members")
	if _, err := f.s.WriteTenant(t.Context(), f.tenant, actor, func(tx datastore.TenantTx) error {
		b, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "creator", MemberType: engine.MemberGroup, MemberID: members.ID})
		if err != nil {
			return err
		}
		return tx.DeleteBinding(t.Context(), b.ID)
	}); err != nil {
		t.Fatal(err)
	}
	if created, _, err := f.s.EnsureTenant(t.Context(), f.tenant, nil, actor, groups...); err != nil || created {
		t.Fatalf("second EnsureTenant = %v, %v, want a no-op", created, err)
	}
	if d := f.check(t, member, pipeline, engine.Create, ""); d.Allowed {
		t.Error("a second EnsureTenant bound a starting group again")
	}

	// A group that cannot be made leaves no tenant behind.
	for name, tc := range map[string]struct {
		group datastore.StartingGroup
		want  error
	}{
		"no external id": {datastore.StartingGroup{Role: "admin"}, datastore.ErrInvalid},
		"unknown role":   {datastore.StartingGroup{ExternalID: "x", Role: "editor"}, datastore.ErrNotFound},
	} {
		tenant := newTenantID()
		if _, _, err := f.s.EnsureTenant(t.Context(), tenant, nil, actor, tc.group); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
		if created, _, err := f.s.EnsureTenant(t.Context(), tenant, nil, actor); err != nil || !created {
			t.Errorf("%s: EnsureTenant again = %v, %v, want a tenant not created before", name, created, err)
		}
	}
}
