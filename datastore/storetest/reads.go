package storetest

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Ids of the worked example's groups and bindings that the reads name.
const (
	everyoneAcme   = "99999999-0000-0000-0000-000000000001"
	dataEng        = "99999999-0000-0000-0000-000000000002"
	oldTeam        = "99999999-0000-0000-0000-000000000003" // a deleted directory group
	everyoneGlobex = "99999999-0000-0000-0000-000000000004"
	platform       = "99999999-0000-0000-0000-000000000006"
	globexEng      = "99999999-0000-0000-0000-000000000007" // a directory group

	adminOldTeam  = "bbbbbbbb-0000-0000-0000-000000000003" // Admin through the deleted group
	adminRick     = "bbbbbbbb-0000-0000-0000-000000000004"
	unprovEditor  = "cccccccc-0000-0000-0000-000000000002"
	nobodysGroup  = "99999999-0000-0000-0000-00000000ffff"
	fixtureAuthor = "test"
)

// checkTenantReads reads the worked example back through the management
// reads, by every rule in the TenantReadTx contract.
func checkTenantReads(t *testing.T, r datastore.TenantReader, snap *engine.Snapshot) {
	t.Run("revision", func(t *testing.T) { readRevision(t, r) })
	t.Run("admins", func(t *testing.T) { readAdmins(t, r, snap) })
	t.Run("roles", func(t *testing.T) { readRoles(t, r) })
	t.Run("bindings", func(t *testing.T) { readBindings(t, r) })
	t.Run("groups", func(t *testing.T) { readGroups(t, r) })
	t.Run("subjects", func(t *testing.T) { readSubjects(t, r) })
}

// read runs fn over tenant and fails the test on an error.
func read(t *testing.T, r datastore.TenantReader, tenant string, fn func(datastore.TenantReadTx) error) uint64 {
	t.Helper()
	rev, err := r.ReadTenant(t.Context(), tenant, fn)
	if err != nil {
		t.Fatal(err)
	}
	return rev
}

func readRevision(t *testing.T, r datastore.TenantReader) {
	ctx := t.Context()
	if rev := read(t, r, Acme, func(datastore.TenantReadTx) error { return nil }); rev != 42 {
		t.Errorf("revision = %d, want 42", rev)
	}
	for _, id := range []string{Unprovisioned, Unknown, strings.ToUpper(Acme), "", "not valid"} {
		_, err := r.ReadTenant(ctx, id, func(datastore.TenantReadTx) error { return nil })
		if !errors.Is(err, datastore.ErrTenantNotProvisioned) {
			t.Errorf("ReadTenant(%q) = %v, want ErrTenantNotProvisioned", id, err)
		}
	}
	stop := errors.New("stop")
	if _, err := r.ReadTenant(ctx, Acme, func(datastore.TenantReadTx) error { return stop }); err != stop { //nolint:errorlint // the contract is fn's error unchanged
		t.Errorf("fn's error came back as %v, want it unchanged", err)
	}
}

func readAdmins(t *testing.T, r datastore.TenantReader, snap *engine.Snapshot) {
	ctx := t.Context()
	subjects := []engine.Subject{derek, rickastley, former, ci, {Type: engine.User, ID: "never-seen"}}
	want := map[engine.Subject]bool{rickastley: true}
	read(t, r, Acme, func(tx datastore.TenantReadTx) error {
		for _, s := range subjects {
			got, err := tx.IsAdmin(ctx, s)
			if err != nil {
				return err
			}
			if engineSays := snap.IsAdmin(Acme, s); got != engineSays || got != want[s] {
				t.Errorf("IsAdmin(%v) = %v; engine says %v, want %v", s, got, engineSays, want[s])
			}
		}
		return nil
	})
	// derek is the Unprovisioned tenant's Admin, which never reaches here,
	// and Globex has no Admin at all.
	read(t, r, Globex, func(tx datastore.TenantReadTx) error {
		if ok, err := tx.IsAdmin(ctx, derek); ok || err != nil {
			t.Errorf("IsAdmin(derek) in globex = %v, %v", ok, err)
		}
		return nil
	})
}

func readRoles(t *testing.T, r datastore.TenantReader) {
	ctx := t.Context()
	read(t, r, Acme, func(tx datastore.TenantReadTx) error {
		roles, total, err := tx.ListRoles(ctx, datastore.Page{Limit: 10})
		if err != nil {
			return err
		}
		if got := roleNames(roles); total != 4 || !slices.Equal(got, []string{"admin", "creator", "viewer", "Pipeline editor"}) {
			t.Errorf("ListRoles = %v (total %d)", got, total)
		}
		for _, role := range roles[:3] {
			if !role.Builtin() || len(role.Permissions) != 0 || role.Description == "" {
				t.Errorf("built-in role %+v", role)
			}
		}
		if roles[0].Description != "Every action on every kind" {
			t.Errorf("admin's description = %q", roles[0].Description)
		}
		wantPerms := []engine.Permission{
			{KindPattern: "filament.pipeline", Action: engine.Invoke},
			{KindPattern: "filament.pipeline", Action: engine.Update},
		}
		if editor := roles[3]; editor.ID != editorRole || !slices.Equal(editor.Permissions, wantPerms) {
			t.Errorf("editor = %+v", editor)
		}
		page, total, err := tx.ListRoles(ctx, datastore.Page{Offset: 2, Limit: 1})
		if err != nil {
			return err
		}
		if got := roleNames(page); total != 4 || !slices.Equal(got, []string{"viewer"}) {
			t.Errorf("ListRoles page 3 = %v (total %d)", got, total)
		}
		if page, _, err := tx.ListRoles(ctx, datastore.Page{Offset: 9, Limit: 5}); err != nil || len(page) != 0 {
			t.Errorf("ListRoles past the end = %v, %v", page, err)
		}

		// The Unprovisioned tenant has a role of the same name, which
		// must not answer for acme.
		if role, err := tx.GetRole(ctx, "Pipeline editor"); err != nil || role.ID != editorRole {
			t.Errorf("GetRole(Pipeline editor) = %+v, %v; want %s", role, err, editorRole)
		}
		if role, err := tx.GetRole(ctx, "admin"); err != nil || !role.Builtin() {
			t.Errorf("GetRole(admin) = %+v, %v", role, err)
		}
		if _, err := tx.GetRole(ctx, "nope"); !errors.Is(err, datastore.ErrNotFound) {
			t.Errorf("GetRole(nope) = %v, want ErrNotFound", err)
		}
		return nil
	})
}

func readBindings(t *testing.T, r datastore.TenantReader) {
	ctx := t.Context()
	read(t, r, Acme, func(tx datastore.TenantReadTx) error {
		all, total, err := tx.ListBindings(ctx, datastore.BindingFilter{}, datastore.Page{Limit: 10})
		if err != nil {
			return err
		}
		want := []string{viewerAll, derekEdits, adminOldTeam, creatorDataEng, adminRick}
		if got := bindingIDs(all); total != 5 || !slices.Equal(got, want) {
			t.Errorf("ListBindings = %v (total %d), want %v oldest first", got, total, want)
		}
		wantRoles := []string{"viewer", "Pipeline editor", "admin", "creator", "admin"}
		for i, b := range all {
			if b.Role != wantRoles[i] || b.CreatedBy != fixtureAuthor || b.CreatedAt.IsZero() {
				t.Errorf("binding %s = %+v, want role %s", b.ID, b, wantRoles[i])
			}
		}
		if b := all[1]; b.MemberType != engine.MemberUser || b.MemberID != "derek" || b.Kind != "filament.pipeline" ||
			b.ResourceID != "abc123" || !b.CreatedAt.Equal(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("derek's binding = %+v", b)
		}

		for name, c := range map[string]struct {
			f    datastore.BindingFilter
			want []string
		}{
			"a role":          {datastore.BindingFilter{Role: "admin"}, []string{adminOldTeam, adminRick}},
			"a custom role":   {datastore.BindingFilter{Role: "Pipeline editor"}, []string{derekEdits}},
			"no such role":    {datastore.BindingFilter{Role: "nope"}, nil},
			"a user":          {datastore.BindingFilter{MemberType: engine.MemberUser, MemberID: "derek"}, []string{derekEdits}},
			"a group":         {datastore.BindingFilter{MemberType: engine.MemberGroup, MemberID: dataEng}, []string{creatorDataEng}},
			"a user's id":     {datastore.BindingFilter{MemberType: engine.MemberService, MemberID: "derek"}, nil},
			"tenant scope":    {datastore.BindingFilter{TenantScope: true}, []string{viewerAll, adminOldTeam, creatorDataEng, adminRick}},
			"a resource":      {datastore.BindingFilter{Kind: "filament.pipeline", ResourceID: "abc123"}, []string{derekEdits}},
			"another one":     {datastore.BindingFilter{Kind: "filament.pipeline", ResourceID: "def456"}, nil},
			"role and member": {datastore.BindingFilter{Role: "admin", MemberType: engine.MemberUser, MemberID: "rickastley"}, []string{adminRick}},
		} {
			got, total, err := tx.ListBindings(ctx, c.f, datastore.Page{Limit: 10})
			if err != nil {
				return err
			}
			if ids := bindingIDs(got); total != len(c.want) || !slices.Equal(ids, c.want) {
				t.Errorf("%s: ListBindings = %v (total %d), want %v", name, ids, total, c.want)
			}
		}

		page, total, err := tx.ListBindings(ctx, datastore.BindingFilter{}, datastore.Page{Offset: 1, Limit: 2})
		if err != nil {
			return err
		}
		if got := bindingIDs(page); total != 5 || !slices.Equal(got, []string{derekEdits, adminOldTeam}) {
			t.Errorf("ListBindings page = %v (total %d)", got, total)
		}
		return nil
	})
}

func readGroups(t *testing.T, r datastore.TenantReader) {
	ctx := t.Context()
	read(t, r, Acme, func(tx datastore.TenantReadTx) error {
		groups, total, err := tx.ListGroups(ctx, "", datastore.Page{Limit: 10})
		if err != nil {
			return err
		}
		if got := groupIDs(groups); total != 3 || !slices.Equal(got, []string{everyoneAcme, dataEng, platform}) {
			t.Errorf("ListGroups = %v (total %d); want Everyone first and the deleted group left out", got, total)
		}
		if g := groups[0]; g.Name != "Everyone" || g.Source != datastore.GroupBuiltin || !g.Builtin {
			t.Errorf("built-in group = %+v", g)
		}
		for search, want := range map[string][]string{
			"PLAT": {platform},
			"a":    {dataEng, platform},
			"one":  {everyoneAcme},
			"team": nil, // only the deleted group matches
			"%":    nil, // matched as text, not as a pattern
			"_":    nil,
		} {
			got, total, err := tx.ListGroups(ctx, search, datastore.Page{Limit: 10})
			if err != nil {
				return err
			}
			if ids := groupIDs(got); total != len(want) || !slices.Equal(ids, want) {
				t.Errorf("ListGroups(%q) = %v (total %d), want %v", search, ids, total, want)
			}
		}

		for name, c := range map[string]struct {
			group string
			want  []engine.Subject
		}{
			// Everyone holds the active users: no inactive users, no services.
			"everyone": {everyoneAcme, []engine.Subject{derek, rickastley}},
			"data-eng": {dataEng, []engine.Subject{rickastley}},
		} {
			got, total, err := tx.ListMembers(ctx, c.group, datastore.Page{Limit: 10})
			if err != nil {
				return err
			}
			if total != len(c.want) || !slices.Equal(got, c.want) {
				t.Errorf("%s: ListMembers = %v (total %d), want %v", name, got, total, c.want)
			}
		}
		page, total, err := tx.ListMembers(ctx, everyoneAcme, datastore.Page{Offset: 1, Limit: 1})
		if err != nil {
			return err
		}
		if total != 2 || !slices.Equal(page, []engine.Subject{rickastley}) {
			t.Errorf("ListMembers page = %v (total %d)", page, total)
		}
		// Deleted, another tenant's, and unknown groups are not found.
		for _, id := range []string{oldTeam, everyoneGlobex, nobodysGroup, "not-a-uuid"} {
			if _, _, err := tx.ListMembers(ctx, id, datastore.Page{Limit: 10}); !errors.Is(err, datastore.ErrNotFound) {
				t.Errorf("ListMembers(%s) = %v, want ErrNotFound", id, err)
			}
		}
		return nil
	})
}

func readSubjects(t *testing.T, r datastore.TenantReader) {
	ctx := t.Context()
	read(t, r, Acme, func(tx datastore.TenantReadTx) error {
		all, total, err := tx.ListSubjects(ctx, "", datastore.Page{Limit: 10})
		if err != nil {
			return err
		}
		want := []engine.Subject{ci, derek, former, rickastley} // by type, then id
		if got := subjectsOf(all); total != 4 || !slices.Equal(got, want) {
			t.Errorf("ListSubjects = %v (total %d), want %v", got, total, want)
		}
		if all[2].Active || !all[1].Active || all[1].Source != datastore.SubjectManual {
			t.Errorf("ListSubjects records = %+v", all)
		}
		got, total, err := tx.ListSubjects(ctx, "RICK", datastore.Page{Limit: 10})
		if err != nil {
			return err
		}
		if total != 1 || !slices.Equal(subjectsOf(got), []engine.Subject{rickastley}) {
			t.Errorf("ListSubjects(RICK) = %v (total %d)", subjectsOf(got), total)
		}
		if s, err := tx.GetSubject(ctx, former); err != nil || s.Active || s.Subject != former {
			t.Errorf("GetSubject(former) = %+v, %v", s, err)
		}
		// A user and a service never share an id's record.
		if _, err := tx.GetSubject(ctx, engine.Subject{Type: engine.Service, ID: "derek"}); !errors.Is(err, datastore.ErrNotFound) {
			t.Errorf("GetSubject(service:derek) = %v, want ErrNotFound", err)
		}
		return nil
	})
	// The Unprovisioned tenant's derek never shows in Globex, which holds
	// only its directory user.
	read(t, r, Globex, func(tx datastore.TenantReadTx) error {
		got, total, err := tx.ListSubjects(ctx, "", datastore.Page{Limit: 10})
		if err != nil || total != 1 || len(got) != 1 || got[0].Subject.ID != "dir-user" || got[0].Source != datastore.SubjectDirectory {
			t.Errorf("globex ListSubjects = %v (total %d), %v", got, total, err)
		}
		return nil
	})
}

// checkDirectoryReadOnly is security.mdx's "the read-only rules for
// directory records": no management write changes a directory subject or
// group, and a refused write changes nothing.
func checkDirectoryReadOnly(t *testing.T, w interface {
	datastore.Reader
	datastore.TenantReader
	datastore.Writer
},
) {
	ctx := t.Context()
	dirUser := engine.Subject{Type: engine.User, ID: "dir-user"}
	for name, fn := range map[string]func(datastore.TenantTx) error{
		"deactivating a directory user": func(tx datastore.TenantTx) error {
			_, err := tx.SetSubjectActive(ctx, dirUser, false)
			return err
		},
		"renaming a directory user": func(tx datastore.TenantTx) error {
			_, err := tx.UpdateSubject(ctx, datastore.SubjectSpec{Subject: dirUser, DisplayName: "renamed"})
			return err
		},
		"renaming a directory group": func(tx datastore.TenantTx) error {
			_, err := tx.RenameGroup(ctx, globexEng, "renamed")
			return err
		},
		"adding to a directory group": func(tx datastore.TenantTx) error {
			return tx.AddMembers(ctx, globexEng, []engine.Subject{dirUser})
		},
		"removing from a directory group": func(tx datastore.TenantTx) error {
			return tx.RemoveMembers(ctx, globexEng, []engine.Subject{dirUser})
		},
		"deleting a directory group": func(tx datastore.TenantTx) error {
			return tx.DeleteGroup(ctx, globexEng)
		},
	} {
		t.Run(name, func(t *testing.T) {
			before := policyOf(t, w, Globex)
			if _, err := w.WriteTenant(ctx, Globex, actor, fn); !errors.Is(err, datastore.ErrReadOnly) {
				t.Errorf("err = %v, want ErrReadOnly", err)
			}
			checkSamePolicy(t, before, policyOf(t, w, Globex))
		})
	}
}

// testAdminsThatDoNotCount checks the Admins IsAdmin and the last-Admin guard
// count, with one query between them: never a resource-scoped Admin, a
// service through Everyone, or another tenant's Admin.
func testAdminsThatDoNotCount(t *testing.T, f *fixture) {
	ctx := t.Context()
	alice, dave, carol := f.addSubject(t, "alice"), f.addSubject(t, "dave"), f.addSubject(t, "carol")
	svc := engine.Subject{Type: engine.Service, ID: "svc"}
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		if _, err := tx.AddSubject(ctx, datastore.SubjectSpec{Subject: svc}); err != nil {
			return err
		}
		if _, err := tx.CreateBinding(ctx, datastore.BindingSpec{Role: "admin", MemberType: engine.MemberUser, MemberID: alice.ID}); err != nil {
			return err
		}
		_, err := tx.CreateBinding(ctx, datastore.BindingSpec{
			Role: "admin", MemberType: engine.MemberUser, MemberID: dave.ID, Kind: f.kind("pipeline"), ResourceID: "p1",
		})
		return err
	})
	// carol is Admin of another tenant only.
	if _, _, err := f.s.EnsureTenant(ctx, newTenantID(), &carol, actor); err != nil {
		t.Fatal(err)
	}
	isAdmin := func(want map[engine.Subject]bool) {
		t.Helper()
		if _, err := f.s.ReadTenant(ctx, f.tenant, func(tx datastore.TenantReadTx) error {
			for s, w := range want {
				if got, err := tx.IsAdmin(ctx, s); got != w || err != nil {
					t.Errorf("IsAdmin(%v) = %v, %v; want %v", s, got, err, w)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	isAdmin(map[engine.Subject]bool{alice: true, dave: false, carol: false, svc: false, {}: false, {Type: engine.User}: false})
	deactivate := func(subjects ...engine.Subject) func(datastore.TenantTx) error {
		return func(tx datastore.TenantTx) error {
			for _, s := range subjects {
				if _, err := tx.SetSubjectActive(ctx, s, false); err != nil {
					return err
				}
			}
			return nil
		}
	}
	// dave's resource-scoped Admin does not keep the tenant managed.
	f.wantErr(t, datastore.ErrLastAdmin, deactivate(alice))

	// Everyone -> Admin makes every active user an Admin, never a service.
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		groups, _, err := tx.ListGroups(ctx, "everyone", datastore.Page{Limit: 1})
		if err != nil || len(groups) != 1 {
			return errors.Join(err, errors.New("no Everyone group"))
		}
		_, err = tx.CreateBinding(ctx, datastore.BindingSpec{Role: "admin", MemberType: engine.MemberGroup, MemberID: groups[0].ID})
		return err
	})
	isAdmin(map[engine.Subject]bool{alice: true, dave: true, carol: true, svc: false})
	f.wantErr(t, datastore.ErrLastAdmin, deactivate(alice, dave, carol))
}

// testAdminsThroughGroups checks IsAdmin through a group bound to Admin and
// for lookalike subjects: only the group's own active members, and never a
// service that shares a user's id, bound directly or through the group.
func testAdminsThroughGroups(t *testing.T, f *fixture) {
	ctx := t.Context()
	alice, bob, x := f.addSubject(t, "alice"), f.addSubject(t, "bob"), f.addSubject(t, "x")
	xService := engine.Subject{Type: engine.Service, ID: "x"}
	aliceService := engine.Subject{Type: engine.Service, ID: "alice"}
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		for _, s := range []engine.Subject{xService, aliceService} {
			if _, err := tx.AddSubject(ctx, datastore.SubjectSpec{Subject: s}); err != nil {
				return err
			}
		}
		ops, err := tx.CreateGroup(ctx, "Ops")
		if err != nil {
			return err
		}
		if err := tx.AddMembers(ctx, ops.ID, []engine.Subject{alice}); err != nil {
			return err
		}
		if _, err := tx.CreateBinding(ctx, datastore.BindingSpec{Role: "admin", MemberType: engine.MemberGroup, MemberID: ops.ID}); err != nil {
			return err
		}
		_, err = tx.CreateBinding(ctx, datastore.BindingSpec{Role: "admin", MemberType: engine.MemberUser, MemberID: x.ID})
		return err
	})
	if _, err := f.s.ReadTenant(ctx, f.tenant, func(tx datastore.TenantReadTx) error {
		for s, want := range map[engine.Subject]bool{alice: true, aliceService: false, bob: false, x: true, xService: false} {
			if got, err := tx.IsAdmin(ctx, s); got != want || err != nil {
				t.Errorf("IsAdmin(%v) = %v, %v; want %v", s, got, err, want)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// testReadYourWrites checks the reads see what the writes stored: display
// names and emails, searches over them, new groups, and the revision.
func testReadYourWrites(t *testing.T, f *fixture) {
	ctx := t.Context()
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		for _, s := range []datastore.SubjectSpec{
			{Subject: user("u-ada"), DisplayName: "Ada Lovelace", Email: "ada@example.com"},
			{Subject: user("u-grace"), DisplayName: "Grace Hopper", Email: "grace@navy.example"},
			{Subject: engine.Subject{Type: engine.Service, ID: "svc-ci"}},
			{Subject: user("u-emile"), DisplayName: "Émile Zola"},
		} {
			if _, err := tx.AddSubject(ctx, s); err != nil {
				return err
			}
		}
		g, err := tx.CreateGroup(ctx, "Navy")
		if err != nil {
			return err
		}
		// Sorts before Everyone by name, so only the built-in-first rule
		// lists Everyone first.
		if _, err := tx.CreateGroup(ctx, "Avengers"); err != nil {
			return err
		}
		if _, err := tx.CreateGroup(ctx, "Équipe"); err != nil {
			return err
		}
		return tx.AddMembers(ctx, g.ID, []engine.Subject{user("u-grace")})
	})
	rev, err := f.s.ReadTenant(ctx, f.tenant, func(tx datastore.TenantReadTx) error {
		for search, want := range map[string][]engine.Subject{
			"lovelace":    {user("u-ada")},
			"NAVY":        {user("u-grace")},
			"u-":          {user("u-ada"), user("u-emile"), user("u-grace")},
			"svc":         {{Type: engine.Service, ID: "svc-ci"}},
			"example.com": {user("u-ada")},
			// Case is folded for ASCII letters only, the same on every backend.
			"ZOLA":  {user("u-emile")},
			"Émile": {user("u-emile")},
			"émile": nil,
		} {
			got, _, err := tx.ListSubjects(ctx, search, datastore.Page{Limit: 10})
			if err != nil {
				return err
			}
			if !slices.Equal(subjectsOf(got), want) {
				t.Errorf("ListSubjects(%q) = %v, want %v", search, subjectsOf(got), want)
			}
		}
		s, err := tx.GetSubject(ctx, user("u-ada"))
		if err != nil || s.DisplayName != "Ada Lovelace" || s.Email != "ada@example.com" || s.Source != datastore.SubjectManual {
			t.Errorf("GetSubject(u-ada) = %+v, %v", s, err)
		}
		all, _, err := tx.ListGroups(ctx, "", datastore.Page{Limit: 10})
		if err != nil {
			return err
		}
		if names := groupNames(all); !slices.Equal(names, []string{"Everyone", "Avengers", "Navy", "Équipe"}) {
			t.Errorf("ListGroups = %v, want Everyone first, then by name", names)
		}
		// Group search folds the case of ASCII letters only, as subject
		// search does.
		for search, want := range map[string][]string{
			"QUIPE":  {"Équipe"},
			"Équipe": {"Équipe"},
			"équipe": nil,
		} {
			got, _, err := tx.ListGroups(ctx, search, datastore.Page{Limit: 10})
			if err != nil {
				return err
			}
			if names := groupNames(got); !slices.Equal(names, want) {
				t.Errorf("ListGroups(%q) = %v, want %v", search, names, want)
			}
		}
		groups, _, err := tx.ListGroups(ctx, "navy", datastore.Page{Limit: 10})
		if err != nil || len(groups) != 1 {
			t.Fatalf("ListGroups(navy) = %v, %v", groups, err)
		}
		members, _, err := tx.ListMembers(ctx, groups[0].ID, datastore.Page{Limit: 10})
		if err != nil || !slices.Equal(members, []engine.Subject{user("u-grace")}) {
			t.Errorf("ListMembers(Navy) = %v, %v", members, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := f.revision(t); rev != want {
		t.Errorf("ReadTenant revision = %d, want the tenant's %d", rev, want)
	}
}

// testLastAdmin checks a write that would leave a tenant with no Admin is
// refused, changes nothing, and is allowed while another Admin remains.
func testLastAdmin(t *testing.T, f *fixture) {
	ctx := t.Context()
	alice, bob, carol := f.addSubject(t, "alice"), f.addSubject(t, "bob"), f.addSubject(t, "carol")
	admin := func(memberType engine.MemberType, id string) datastore.BindingSpec {
		return datastore.BindingSpec{Role: "admin", MemberType: memberType, MemberID: id}
	}

	// A tenant with no Admin yet can be written: this is how one gets its
	// first Admin, and how a product purges one that never had any.
	var aliceAdmin, groupAdmin datastore.Binding
	var admins datastore.Group
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		var err error
		if aliceAdmin, err = tx.CreateBinding(ctx, admin(engine.MemberUser, alice.ID)); err != nil {
			return err
		}
		// Reads in a write see the write's own changes.
		if ok, err := tx.IsAdmin(ctx, alice); !ok || err != nil {
			t.Errorf("IsAdmin(alice) in the write that bound her = %v, %v", ok, err)
		}
		if admins, err = tx.CreateGroup(ctx, "admins"); err != nil {
			return err
		}
		if err := tx.AddMembers(ctx, admins.ID, []engine.Subject{bob}); err != nil {
			return err
		}
		groupAdmin, err = tx.CreateBinding(ctx, admin(engine.MemberGroup, admins.ID))
		return err
	})

	// Alice can go while bob, through his group, remains.
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error { return tx.DeleteBinding(ctx, aliceAdmin.ID) })

	// bob is the last Admin now. Every way of removing him is refused.
	for name, fn := range map[string]func(datastore.TenantTx) error{
		"deactivating him": func(tx datastore.TenantTx) error {
			_, err := tx.SetSubjectActive(ctx, bob, false)
			return err
		},
		"removing him from the group": func(tx datastore.TenantTx) error {
			return tx.RemoveMembers(ctx, admins.ID, []engine.Subject{bob})
		},
		"deleting the group's binding": func(tx datastore.TenantTx) error {
			return tx.DeleteBinding(ctx, groupAdmin.ID)
		},
		// The guard sees the end of the write, not each step.
		"adding and removing one in one write": func(tx datastore.TenantTx) error {
			if _, err := tx.CreateBinding(ctx, admin(engine.MemberUser, carol.ID)); err != nil {
				return err
			}
			if _, err := tx.SetSubjectActive(ctx, bob, false); err != nil {
				return err
			}
			_, err := tx.SetSubjectActive(ctx, carol, false)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) { f.wantErr(t, datastore.ErrLastAdmin, fn) })
	}

	// Handing over in one write is fine: an Admin remains at the end. bob
	// goes first, so the tenant has no Admin in between, and a guard run
	// after each step instead of at the end would refuse this.
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		if _, err := tx.SetSubjectActive(ctx, bob, false); err != nil {
			return err
		}
		_, err := tx.CreateBinding(ctx, admin(engine.MemberUser, carol.ID))
		return err
	})

	// Everyone bound to Admin makes every active user one, so carol can go
	// while bob, active again, remains.
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		if _, err := tx.SetSubjectActive(ctx, bob, true); err != nil {
			return err
		}
		groups, _, err := tx.ListGroups(ctx, "everyone", datastore.Page{Limit: 1})
		if err != nil || len(groups) != 1 {
			return errors.Join(err, errors.New("no Everyone group"))
		}
		if _, err := tx.CreateBinding(ctx, admin(engine.MemberGroup, groups[0].ID)); err != nil {
			return err
		}
		if err := tx.RemoveMembers(ctx, admins.ID, []engine.Subject{bob}); err != nil {
			return err
		}
		_, err = tx.SetSubjectActive(ctx, carol, false)
		return err
	})
	if _, err := f.s.ReadTenant(ctx, f.tenant, func(tx datastore.TenantReadTx) error {
		for s, want := range map[engine.Subject]bool{alice: true, bob: true, carol: false, user("never-seen"): false} {
			if got, err := tx.IsAdmin(ctx, s); got != want || err != nil {
				t.Errorf("IsAdmin(%v) through Everyone = %v, %v; want %v", s, got, err, want)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func roleNames(roles []datastore.Role) []string {
	names := make([]string, 0, len(roles))
	for _, r := range roles {
		names = append(names, r.Name)
	}
	return names
}

func bindingIDs(bs []datastore.Binding) []string {
	ids := make([]string, 0, len(bs))
	for _, b := range bs {
		ids = append(ids, b.ID)
	}
	return ids
}

func groupIDs(gs []datastore.Group) []string {
	ids := make([]string, 0, len(gs))
	for _, g := range gs {
		ids = append(ids, g.ID)
	}
	return ids
}

func groupNames(gs []datastore.Group) []string {
	names := make([]string, 0, len(gs))
	for _, g := range gs {
		names = append(names, g.Name)
	}
	return names
}

func subjectsOf(ss []datastore.Subject) []engine.Subject {
	out := make([]engine.Subject, 0, len(ss))
	for _, s := range ss {
		out = append(out, s.Subject)
	}
	return out
}
