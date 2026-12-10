package server_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/server"
)

const (
	pipeline = "filament.pipeline"
	run      = "filament.run"
	legacy   = "filament.legacy"
)

var (
	read   = latchkeyv1.Action_ACTION_READ
	update = latchkeyv1.Action_ACTION_UPDATE
	del    = latchkeyv1.Action_ACTION_DELETE
	invoke = latchkeyv1.Action_ACTION_INVOKE
)

// acme is the tenant the authorization tests share. Filament has
// registered pipelines and their runs, and retired filament.legacy. Derek is
// acme's first Admin, every user reads through Everyone -> viewer, and
// Bob is a creator on pipeline p1 only. Eve has been deactivated, though her
// token still works. Alice has never been seen.
type acme struct {
	api
	rev        uint64 // acme's access revision once seeded
	viewerID   string // the Everyone -> viewer binding
	bobOnP1ID  string // bob's binding on p1
	everyoneID string // the Everyone group id
}

func seedAcme(t *testing.T, opts ...server.Option) acme {
	t.Helper()
	a := acme{api: start(t, opts...)}
	register(t, a.api, "filament", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: []*latchkeyv1.Kind{
		{Name: pipeline, Actions: []latchkeyv1.Action{read, latchkeyv1.Action_ACTION_CREATE, update, del, invoke}, ResourceScoped: true},
		{Name: run, Actions: []latchkeyv1.Action{read}, ParentKind: pipeline},
		{Name: legacy, Actions: []latchkeyv1.Action{read}},
	}})
	if _, err := a.domains.RetireKind(t.Context(), as("ops", &latchkeyv1.RetireKindRequest{Kind: legacy})); err != nil {
		t.Fatal(err)
	}
	if _, err := a.tenants.EnsureTenant(t.Context(), as("filament", &latchkeyv1.EnsureTenantRequest{
		Tenant: "acme", FirstAdmin: &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "derek"},
	})); err != nil {
		t.Fatal(err)
	}
	// Tenant writes have no RPC yet, so these go to the store, as another
	// replica's would.
	rev, err := a.store.WriteTenant(t.Context(), "acme", datastore.Actor{ID: "test"}, func(tx datastore.TenantTx) error {
		if _, err := tx.AddSubject(t.Context(), datastore.SubjectSpec{Subject: bob}); err != nil {
			return err
		}
		if _, err := tx.AddSubject(t.Context(), datastore.SubjectSpec{Subject: eve}); err != nil {
			return err
		}
		if _, err := tx.SetSubjectActive(t.Context(), eve, false); err != nil {
			return err
		}
		b, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{
			Role: "creator", MemberType: engine.MemberUser, MemberID: "bob", Kind: pipeline, ResourceID: "p1",
		})
		a.bobOnP1ID = b.ID
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	a.rev = rev
	tenant, err := a.store.LoadTenant(t.Context(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	all, _ := tenant.Everyone()
	a.everyoneID = all.ID
	for _, b := range tenant.Bindings {
		if b.RoleID == engine.ViewerRoleID {
			a.viewerID = b.ID
		}
	}
	return a
}

func subject(s engine.Subject) *latchkeyv1.Subject {
	t := latchkeyv1.SubjectType_SUBJECT_TYPE_USER
	if s.Type == engine.Service {
		t = latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE
	}
	return &latchkeyv1.Subject{Type: t, Id: s.ID}
}

// on builds a check in acme. The first check of a test passes the seeded
// revision, so the snapshot has read the seed.
func (a acme) on(who engine.Subject, kind string, action latchkeyv1.Action, resource string) *latchkeyv1.CheckRequest {
	return &latchkeyv1.CheckRequest{Tenant: "acme", Subject: subject(who), Kind: kind, Action: action, ResourceId: resource, MinRevision: a.rev}
}

func (a acme) check(t *testing.T, token string, req *latchkeyv1.CheckRequest) *latchkeyv1.CheckResponse {
	t.Helper()
	resp, err := a.authz.Check(t.Context(), as(token, req))
	if err != nil {
		t.Fatalf("Check(%v): %v", req, err)
	}
	return resp.Msg
}

func TestCheck(t *testing.T) {
	a := seedAcme(t)
	for _, tc := range []struct {
		name    string
		req     *latchkeyv1.CheckRequest
		allowed bool
		binding string
		reason  latchkeyv1.DenyReason
	}{
		{"an unseen user reads through Everyone", a.on(alice, pipeline, read, ""), true, a.viewerID, 0},
		{"viewer cannot update", a.on(alice, pipeline, update, "p1"), false, "", latchkeyv1.DenyReason_DENY_REASON_NO_BINDING},
		{"creator on p1 updates p1", a.on(bob, pipeline, update, "p1"), true, a.bobOnP1ID, 0},
		{"creator on p1 cannot update p2", a.on(bob, pipeline, update, "p2"), false, "", latchkeyv1.DenyReason_DENY_REASON_NO_BINDING},
		{"admin deletes anything", a.on(derek, pipeline, del, "p2"), true, "", 0},
		{"an unknown service", a.on(robot, pipeline, read, ""), false, "", latchkeyv1.DenyReason_DENY_REASON_SUBJECT_UNKNOWN},
		{"a deactivated user", a.on(eve, pipeline, read, ""), false, "", latchkeyv1.DenyReason_DENY_REASON_SUBJECT_INACTIVE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := a.check(t, "filament", tc.req)
			if d.GetAllowed() != tc.allowed || d.GetReason() != tc.reason {
				t.Errorf("decision = %v, want allowed %v, reason %v", d, tc.allowed, tc.reason)
			}
			if tc.binding != "" && d.GetBindingId() != tc.binding {
				t.Errorf("binding = %q, want %q", d.GetBindingId(), tc.binding)
			}
			if tc.allowed && d.GetBindingId() == "" {
				t.Error("an allow names no binding")
			}
			if d.GetRevision() != a.rev || d.GetInstanceRevision() == 0 {
				t.Errorf("revisions = %d and %d, want %d and the instance's", d.GetRevision(), d.GetInstanceRevision(), a.rev)
			}
		})
	}

	// Impersonation allows only read.
	staff := subject(engine.Subject{Type: engine.User, ID: "support-staff"})
	req := a.on(derek, pipeline, update, "p1")
	req.Actor = staff
	if d := a.check(t, "filament", req); d.GetAllowed() || d.GetReason() != latchkeyv1.DenyReason_DENY_REASON_IMPERSONATION_NOT_ALLOWED {
		t.Errorf("impersonated update = %v, want impersonation denied", d)
	}
	req = a.on(derek, pipeline, read, "")
	req.Actor = staff
	if d := a.check(t, "filament", req); !d.GetAllowed() {
		t.Errorf("impersonated read = %v, want allowed", d)
	}
}

// A misconfigured product gets an error, not a deny.
func TestCheckErrors(t *testing.T) {
	a := seedAcme(t)
	untyped := a.on(alice, pipeline, read, "")
	untyped.Subject.Type = latchkeyv1.SubjectType_SUBJECT_TYPE_UNSPECIFIED
	anonymous := a.on(alice, pipeline, read, "")
	anonymous.Subject.Id = ""
	anonymousActor := a.on(alice, pipeline, read, "")
	anonymousActor.Actor = &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER}
	for _, tc := range []struct {
		name string
		req  *latchkeyv1.CheckRequest
		want connect.Code
	}{
		{"unknown kind", a.on(alice, "filament.nope", read, ""), connect.CodeInvalidArgument},
		{"action the kind lacks", a.on(alice, run, invoke, "r1"), connect.CodeInvalidArgument},
		{"no resource id", a.on(alice, pipeline, update, ""), connect.CodeInvalidArgument},
		{"no action", a.on(alice, pipeline, latchkeyv1.Action_ACTION_UNSPECIFIED, ""), connect.CodeInvalidArgument},
		{"subject with no type", untyped, connect.CodeInvalidArgument},
		{"subject with no id", anonymous, connect.CodeInvalidArgument},
		{"actor with no id", anonymousActor, connect.CodeInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := a.authz.Check(t.Context(), as("filament", tc.req))
			if got := codeOf(err); got != tc.want {
				t.Errorf("code = %v (%v), want %v", got, err, tc.want)
			}
		})
	}
}

// A retired kind and a missing tenant are answers, not errors: each denies
// with its own reason, and a batch answers its other checks. An Admin is
// denied on a retired kind too.
func TestCheckDeniesRetiredKindsAndMissingTenants(t *testing.T) {
	a := seedAcme(t)
	if d := a.check(t, "filament", a.on(derek, legacy, read, "")); d.GetAllowed() || d.GetReason() != latchkeyv1.DenyReason_DENY_REASON_KIND_RETIRED {
		t.Errorf("Admin on a retired kind = %v, want denied as retired", d)
	}
	elsewhere := a.on(alice, pipeline, read, "")
	elsewhere.Tenant, elsewhere.MinRevision = "initech", 0
	if d := a.check(t, "filament", elsewhere); d.GetAllowed() || d.GetReason() != latchkeyv1.DenyReason_DENY_REASON_TENANT_NOT_PROVISIONED || d.GetRevision() != 0 {
		t.Errorf("missing tenant = %v, want denied as not provisioned at revision 0", d)
	}
	// A caller of the missing tenant checking itself gets the same deny.
	mine := &latchkeyv1.CheckRequest{Tenant: "initech", Subject: subject(ivan), Kind: pipeline, Action: read}
	if d := a.check(t, "ivan", mine); d.GetAllowed() || d.GetReason() != latchkeyv1.DenyReason_DENY_REASON_TENANT_NOT_PROVISIONED {
		t.Errorf("ivan checking itself in a missing tenant = %v, want denied as not provisioned", d)
	}

	resp, err := a.authz.CheckBatch(t.Context(), as("filament", &latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{
		a.on(bob, pipeline, read, ""), a.on(bob, legacy, read, ""),
	}}))
	if err != nil {
		t.Fatal(err)
	}
	if r := resp.Msg.GetResults(); !r[0].GetAllowed() || r[1].GetAllowed() || r[1].GetReason() != latchkeyv1.DenyReason_DENY_REASON_KIND_RETIRED {
		t.Errorf("mixed batch = %v, want the live check allowed and the retired one denied", r)
	}
	resp, err = a.authz.CheckBatch(t.Context(), as("filament", &latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{elsewhere, elsewhere}}))
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range resp.Msg.GetResults() {
		if r.GetAllowed() || r.GetReason() != latchkeyv1.DenyReason_DENY_REASON_TENANT_NOT_PROVISIONED {
			t.Errorf("batch in a missing tenant, check %d = %v", i, r)
		}
	}
}

// Writes made around this server, as through another replica, are read as
// soon as a check asks for their revision.
func TestCheckReadsYourWrites(t *testing.T) {
	a := seedAcme(t)
	a.check(t, "filament", a.on(alice, pipeline, read, "")) // caught up to the seed

	rev, err := a.store.WriteTenant(t.Context(), "acme", datastore.Actor{ID: "test"}, func(tx datastore.TenantTx) error {
		_, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{
			Role: "creator", MemberType: engine.MemberUser, MemberID: "bob", Kind: pipeline, ResourceID: "p9",
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	stale := a.on(bob, pipeline, update, "p9")
	stale.MinRevision = 0
	if d := a.check(t, "filament", stale); d.GetAllowed() {
		t.Fatalf("decision = %v; the poll ran early, so this test proves nothing", d)
	}
	fresh := a.on(bob, pipeline, update, "p9")
	fresh.MinRevision = rev
	if d := a.check(t, "filament", fresh); !d.GetAllowed() || d.GetRevision() != rev {
		t.Errorf("with min_revision = %v, want allowed at %d", d, rev)
	}

	// A revision the database never reached denies after one read, without
	// waiting: a caller cannot make the server poll for one.
	never := a.on(bob, pipeline, update, "p9")
	never.MinRevision = rev + 100
	start := time.Now()
	d := a.check(t, "filament", never)
	if d.GetAllowed() || d.GetReason() != latchkeyv1.DenyReason_DENY_REASON_REVISION_TIMEOUT || d.GetRevision() != rev || d.GetInstanceRevision() == 0 {
		t.Errorf("decision = %v, want a revision timeout at %d with the instance revision", d, rev)
	}
	if waited := time.Since(start); waited > 500*time.Millisecond {
		t.Errorf("waited %v for a revision that cannot arrive", waited)
	}
	neverKind := a.on(bob, pipeline, read, "")
	neverKind.MinRevision, neverKind.MinInstanceRevision = 0, 1<<40
	if d := a.check(t, "filament", neverKind); d.GetReason() != latchkeyv1.DenyReason_DENY_REASON_REVISION_TIMEOUT {
		t.Errorf("unreached instance revision = %v, want a revision timeout", d)
	}

	// So is a kind, by its instance revision.
	instanceRev, err := a.store.WriteInstance(t.Context(), datastore.Actor{ID: "test"}, func(tx datastore.InstanceTx) error {
		_, _, err := tx.RegisterDomain(t.Context(), datastore.DomainSpec{
			Name: "filament", Version: "1.1.0", Kinds: []engine.Kind{{Name: "filament.sink", Actions: []engine.Action{engine.Read}}},
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sink := a.on(alice, "filament.sink", read, "")
	sink.MinInstanceRevision = instanceRev
	if d := a.check(t, "filament", sink); !d.GetAllowed() || d.GetInstanceRevision() != instanceRev {
		t.Errorf("new kind = %v, want allowed at instance revision %d", d, instanceRev)
	}

	// So is a tenant provisioned elsewhere, with no revision asked for.
	if _, _, err := a.store.EnsureTenant(t.Context(), "initech", nil, datastore.Actor{ID: "test"}); err != nil {
		t.Fatal(err)
	}
	other := a.on(alice, pipeline, read, "")
	other.Tenant, other.MinRevision = "initech", 0
	if d := a.check(t, "filament", other); !d.GetAllowed() {
		t.Errorf("new tenant = %v, want allowed through its Everyone", d)
	}
}

// An unseen user a check lets in is saved in the background.
func TestJustInTimeUsersAreSaved(t *testing.T) {
	a := seedAcme(t)
	carol := engine.Subject{Type: engine.User, ID: "carol"}
	if d := a.check(t, "filament", a.on(carol, pipeline, read, "")); !d.GetAllowed() {
		t.Fatalf("decision = %v, want allowed", d)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		tenant, err := a.store.LoadTenant(t.Context(), "acme")
		if err != nil {
			t.Fatal(err)
		}
		if rec, ok := tenant.Subjects[carol]; ok {
			if !rec.Active {
				t.Error("the saved user is inactive")
			}
			if tenant.Revision != a.rev {
				t.Errorf("saving a user moved the revision to %d from %d", tenant.Revision, a.rev)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("carol was never saved")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Staff acting as a product may check, but a check they make saves nobody,
// since a caller acting as someone else may only read. The saver works
// through its queue in order, so once a later user's save lands, an earlier
// one would have too.
func TestImpersonatedChecksSaveNobody(t *testing.T) {
	a := seedAcme(t)
	carol := engine.Subject{Type: engine.User, ID: "carol"}
	dave := engine.Subject{Type: engine.User, ID: "dave"}
	if d := a.check(t, "filament-as-staff", a.on(carol, pipeline, read, "")); !d.GetAllowed() {
		t.Fatalf("decision = %v, want allowed through Everyone", d)
	}
	if _, err := a.authz.CheckBatch(t.Context(), as("filament-as-staff", &latchkeyv1.CheckBatchRequest{
		Checks: []*latchkeyv1.CheckRequest{a.on(carol, pipeline, read, "")},
	})); err != nil {
		t.Fatal(err)
	}
	if d := a.check(t, "filament", a.on(dave, pipeline, read, "")); !d.GetAllowed() {
		t.Fatalf("decision = %v, want allowed through Everyone", d)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		tenant, err := a.store.LoadTenant(t.Context(), "acme")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := tenant.Subjects[dave]; ok {
			if _, saved := tenant.Subjects[carol]; saved {
				t.Error("a check by staff acting as filament saved carol")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("dave was never saved")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCheckBatch(t *testing.T) {
	a := seedAcme(t)
	batch := func(checks ...*latchkeyv1.CheckRequest) (*latchkeyv1.CheckBatchResponse, error) {
		resp, err := a.authz.CheckBatch(t.Context(), as("filament", &latchkeyv1.CheckBatchRequest{Checks: checks}))
		if err != nil {
			return nil, err
		}
		return resp.Msg, nil
	}

	resp, err := batch(a.on(bob, pipeline, read, ""), a.on(bob, pipeline, update, "p1"), a.on(bob, pipeline, update, "p2"))
	if err != nil {
		t.Fatal(err)
	}
	var allowed []bool
	for _, r := range resp.GetResults() {
		allowed = append(allowed, r.GetAllowed())
	}
	if !slices.Equal(allowed, []bool{true, true, false}) {
		t.Errorf("allowed = %v, want true, true, false", allowed)
	}
	if resp.GetRevision() != a.rev || resp.GetInstanceRevision() == 0 {
		t.Errorf("batch revisions = %d and %d", resp.GetRevision(), resp.GetInstanceRevision())
	}
	for i, r := range resp.GetResults() {
		if r.GetRevision() != resp.GetRevision() || r.GetInstanceRevision() != resp.GetInstanceRevision() {
			t.Errorf("result %d at %d and %d, not the batch's revisions", i, r.GetRevision(), r.GetInstanceRevision())
		}
	}

	// The batch waits for the highest revision any check asks for.
	rev, err := a.store.WriteTenant(t.Context(), "acme", datastore.Actor{ID: "test"}, func(tx datastore.TenantTx) error {
		_, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{
			Role: "creator", MemberType: engine.MemberUser, MemberID: "bob", Kind: pipeline, ResourceID: "p7",
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	later := a.on(bob, pipeline, update, "p7")
	later.MinRevision = rev
	resp, err = batch(a.on(bob, pipeline, read, ""), later)
	if err != nil || !resp.GetResults()[1].GetAllowed() || resp.GetRevision() != rev {
		t.Errorf("batch = %v, %v; want p7 allowed at %d", resp, err, rev)
	}

	elsewhere := a.on(bob, pipeline, read, "")
	elsewhere.Tenant = "globex"
	tooMany := make([]*latchkeyv1.CheckRequest, 1001)
	for i := range tooMany {
		tooMany[i] = a.on(bob, pipeline, read, "")
	}
	for name, tc := range map[string]struct {
		checks []*latchkeyv1.CheckRequest
		want   connect.Code
	}{
		"no checks":       {nil, connect.CodeInvalidArgument},
		"two tenants":     {[]*latchkeyv1.CheckRequest{a.on(bob, pipeline, read, ""), elsewhere}, connect.CodeInvalidArgument},
		"more than 1,000": {tooMany, connect.CodeInvalidArgument},
		"one bad check":   {[]*latchkeyv1.CheckRequest{a.on(bob, pipeline, read, ""), a.on(bob, "filament.nope", read, "")}, connect.CodeInvalidArgument},
	} {
		if _, err := batch(tc.checks...); codeOf(err) != tc.want {
			t.Errorf("%s: code = %v (%v), want %v", name, codeOf(err), err, tc.want)
		}
	}
}

func TestAuthorizationRules(t *testing.T) {
	a := seedAcme(t)
	a.check(t, "filament", a.on(alice, pipeline, read, "")) // caught up to the seed
	inGlobex := a.on(alice, pipeline, read, "")
	inGlobex.Tenant = "globex"

	check := func(req *latchkeyv1.CheckRequest) func(string) error {
		return func(token string) error {
			_, err := a.authz.Check(t.Context(), as(token, req))
			return err
		}
	}
	batch := func(checks ...*latchkeyv1.CheckRequest) func(string) error {
		return func(token string) error {
			_, err := a.authz.CheckBatch(t.Context(), as(token, &latchkeyv1.CheckBatchRequest{Checks: checks}))
			return err
		}
	}
	explain := func(tenant string, who engine.Subject) func(string) error {
		return func(token string) error {
			_, err := a.authz.ExplainAccess(t.Context(), as(token, &latchkeyv1.ExplainAccessRequest{Tenant: tenant, Subject: subject(who)}))
			return err
		}
	}
	for _, tc := range []struct {
		name  string
		call  func(string) error
		token string
		want  connect.Code
	}{
		{"an owner checks anyone", check(a.on(bob, pipeline, read, "")), "filament", 0},
		{"a user checks itself", check(a.on(alice, pipeline, read, "")), "alice", 0},
		{"a user checks another", check(a.on(bob, pipeline, read, "")), "alice", connect.CodePermissionDenied},
		{"a user checks itself in another tenant", check(inGlobex), "alice", connect.CodePermissionDenied},
		{"a deactivated user checks itself", check(a.on(eve, pipeline, read, "")), "eve", connect.CodePermissionDenied},
		{"an unknown service checks itself", check(a.on(robot, pipeline, read, "")), "robot", connect.CodePermissionDenied},
		{"an operator checks", check(a.on(bob, pipeline, read, "")), "ops", connect.CodePermissionDenied},
		{"an owner's id from a tenant checks", check(a.on(bob, pipeline, read, "")), "tenant-filament", connect.CodePermissionDenied},

		{"a user batches on itself", batch(a.on(alice, pipeline, read, ""), a.on(alice, pipeline, update, "p1")), "alice", 0},
		{"a user batches on another", batch(a.on(alice, pipeline, read, ""), a.on(bob, pipeline, read, "")), "alice", connect.CodePermissionDenied},
		{"an owner's id from a tenant batches", batch(a.on(bob, pipeline, read, "")), "tenant-filament", connect.CodePermissionDenied},

		{"a user explains itself", explain("acme", alice), "alice", 0},
		{"a user explains another", explain("acme", derek), "alice", connect.CodePermissionDenied},
		{"a deactivated user explains itself", explain("acme", eve), "eve", connect.CodePermissionDenied},
		{"a deactivated user batches on itself", batch(a.on(eve, pipeline, read, "")), "eve", connect.CodePermissionDenied},
		{"an admin explains anyone in its tenant", explain("acme", bob), "derek", 0},
		{"an admin explains in another tenant", explain("globex", bob), "derek", connect.CodePermissionDenied},
		{"an owner explains", explain("acme", bob), "filament", connect.CodePermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := codeOf(tc.call(tc.token)); got != tc.want {
				t.Errorf("code = %v, want %v", got, tc.want)
			}
		})
	}
}

// security.mdx: a tenant's Admin may explain anyone in it. Whether the
// caller is an Admin is read from the database, as the management API reads
// it, so a revocation another replica wrote counts before this replica's
// snapshot hears of it, and so does a new grant.
func TestExplainOthersReadsAdminFromTheDatabase(t *testing.T) {
	a := seedAcme(t)
	a.check(t, "filament", a.on(alice, pipeline, read, "")) // caught up to the seed
	explain := func(token string, about engine.Subject) error {
		_, err := a.authz.ExplainAccess(t.Context(), as(token, &latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: subject(about)}))
		return err
	}
	if err := explain("derek", bob); err != nil {
		t.Fatalf("acme's Admin explaining bob: %v", err)
	}
	if err := explain("bob", derek); codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("bob, not an Admin, explaining derek: %v, want PermissionDenied", err)
	}
	// Another replica makes bob an Admin and revokes derek. This replica's
	// snapshot has heard of neither.
	if _, err := a.store.WriteTenant(t.Context(), "acme", datastore.Actor{ID: "test"}, func(tx datastore.TenantTx) error {
		if _, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "admin", MemberType: engine.MemberUser, MemberID: bob.ID}); err != nil {
			return err
		}
		bindings, _, err := tx.ListBindings(t.Context(), datastore.BindingFilter{Role: "admin", MemberType: engine.MemberUser, MemberID: derek.ID}, datastore.Page{Limit: 10})
		if err != nil || len(bindings) != 1 {
			return errors.Join(err, fmt.Errorf("derek's Admin bindings: %v", bindings))
		}
		return tx.DeleteBinding(t.Context(), bindings[0].ID)
	}); err != nil {
		t.Fatal(err)
	}
	if err := explain("derek", bob); codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("a revoked Admin explaining bob: %v, want PermissionDenied", err)
	}
	if err := explain("bob", derek); err != nil {
		t.Errorf("a new Admin explaining derek: %v", err)
	}
	if err := explain("derek", derek); err != nil {
		t.Errorf("derek explaining himself: %v", err)
	}

	// Everyone bound to Admin makes nora, unseen until now, an Admin as soon
	// as she is stored, before the snapshot hears of either.
	if _, err := a.store.WriteTenant(t.Context(), "acme", datastore.Actor{ID: "test"}, func(tx datastore.TenantTx) error {
		if _, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "admin", MemberType: engine.MemberGroup, MemberID: a.everyoneID}); err != nil {
			return err
		}
		_, err := tx.AddSubject(t.Context(), datastore.SubjectSpec{Subject: engine.Subject{Type: engine.User, ID: "nora"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := explain("nora", bob); err != nil {
		t.Errorf("a user made an Admin through Everyone explaining bob: %v", err)
	}
}

func TestExplainAccess(t *testing.T) {
	a := seedAcme(t)
	a.check(t, "filament", a.on(alice, pipeline, read, "")) // caught up to the seed
	explain := func(req *latchkeyv1.ExplainAccessRequest) (*latchkeyv1.ExplainAccessResponse, error) {
		resp, err := a.authz.ExplainAccess(t.Context(), as("derek", req))
		if err != nil {
			return nil, err
		}
		return resp.Msg, nil
	}

	e, err := explain(&latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: subject(bob), Kind: pipeline, Action: update, ResourceId: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	if !e.GetSubjectKnown() || !e.GetSubject().GetActive() || !slices.Contains(e.GetGroupIds(), a.everyoneID) {
		t.Errorf("subject = known %v, %v, groups %v", e.GetSubjectKnown(), e.GetSubject(), e.GetGroupIds())
	}
	roles := map[string]*latchkeyv1.EffectiveBinding{}
	for _, b := range e.GetBindings() {
		roles[b.GetBinding().GetRole()] = b
	}
	if v := roles["viewer"]; v == nil || v.GetViaGroupId() != a.everyoneID || v.GetBinding().GetScope().GetTenant() == nil {
		t.Errorf("viewer binding = %v, want tenant scope through Everyone", v)
	}
	if c := roles["creator"]; c == nil || c.GetBinding().GetId() != a.bobOnP1ID ||
		c.GetBinding().GetScope().GetResource().GetId() != "p1" || c.GetBinding().GetMember().GetSubject().GetId() != "bob" {
		t.Errorf("creator binding = %v, want bob's on p1", c)
	}
	if d := e.GetDecision(); !d.GetAllowed() || d.GetBindingId() != a.bobOnP1ID {
		t.Errorf("decision = %v, want allowed by bob's binding", d)
	}
	if e.GetRevision() != a.rev {
		t.Errorf("revision = %d, want %d", e.GetRevision(), a.rev)
	}

	// An unseen user is not known, still reads through Everyone, and is
	// not saved for having been explained.
	carol := engine.Subject{Type: engine.User, ID: "carol"}
	e, err = explain(&latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: subject(carol)})
	if err != nil {
		t.Fatal(err)
	}
	if e.GetSubjectKnown() || len(e.GetBindings()) != 1 || e.GetDecision() != nil {
		t.Errorf("unseen user = known %v, %d bindings, decision %v", e.GetSubjectKnown(), len(e.GetBindings()), e.GetDecision())
	}
	time.Sleep(100 * time.Millisecond) // long enough for a save, were one queued
	if tenant, err := a.store.LoadTenant(t.Context(), "acme"); err != nil {
		t.Fatal(err)
	} else if _, saved := tenant.Subjects[carol]; saved {
		t.Error("explaining an unseen user saved it")
	}

	if _, err := explain(&latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER}}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("subject with no id: code = %v, want invalid_argument", codeOf(err))
	}
	if _, err := explain(&latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: subject(bob), Kind: pipeline}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("kind with no action: code = %v, want invalid_argument", codeOf(err))
	}

	// A decision on a retired kind is a deny.
	e, err = explain(&latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: subject(bob), Kind: legacy, Action: read})
	if err != nil {
		t.Fatal(err)
	}
	if d := e.GetDecision(); d.GetAllowed() || d.GetReason() != latchkeyv1.DenyReason_DENY_REASON_KIND_RETIRED {
		t.Errorf("decision on a retired kind = %v, want denied as retired", d)
	}
}

// A replica that has not confirmed its snapshot within the limit refuses
// rather than answer from policy that may be revoked.
func TestStaleSnapshotIsUnavailable(t *testing.T) {
	a := seedAcme(t, server.WithMaxStaleness(time.Nanosecond))
	_, err := a.authz.Check(t.Context(), as("filament", a.on(alice, pipeline, read, "")))
	if codeOf(err) != connect.CodeUnavailable {
		t.Errorf("code = %v, want unavailable", codeOf(err))
	}
	_, err = a.authz.ExplainAccess(t.Context(), as("alice", &latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: subject(alice)}))
	if codeOf(err) != connect.CodeUnavailable {
		t.Errorf("explain: code = %v, want unavailable", codeOf(err))
	}
	_, err = a.authz.CheckBatch(t.Context(), as("filament", &latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{a.on(alice, pipeline, read, "")}}))
	if codeOf(err) != connect.CodeUnavailable {
		t.Errorf("batch: code = %v, want unavailable", codeOf(err))
	}
}

// A replica that goes stale answers again once a read confirms its policy.
func TestStaleSnapshotRecovers(t *testing.T) {
	a := seedAcme(t, server.WithMaxStaleness(300*time.Millisecond))
	a.check(t, "filament", a.on(alice, pipeline, read, "")) // reads, so confirms
	time.Sleep(400 * time.Millisecond)
	stale := a.on(alice, pipeline, read, "")
	stale.MinRevision = 0
	if _, err := a.authz.Check(t.Context(), as("filament", stale)); codeOf(err) != connect.CodeUnavailable {
		t.Fatalf("code = %v, want unavailable once stale", codeOf(err))
	}
	// Asking for a revision past the snapshot makes the server read, which
	// confirms the tenant, as the poll would.
	ahead := a.on(alice, pipeline, read, "")
	ahead.MinRevision = a.rev + 1
	if _, err := a.authz.Check(t.Context(), as("filament", ahead)); err != nil {
		t.Fatalf("after a read: %v, want an answer", err)
	}
	if d := a.check(t, "filament", stale); !d.GetAllowed() {
		t.Errorf("decision = %v, want allowed once confirmed", d)
	}
}

// The permission and the decision come from the same snapshot: a caller
// whose state changed in a revision it asks for is judged on that revision.
func TestCallerJudgedOnTheAnsweringSnapshot(t *testing.T) {
	a := seedAcme(t)
	a.check(t, "filament", a.on(alice, pipeline, read, "")) // caught up to the seed

	// Eve is reactivated around this server, and asks with that revision.
	rev, err := a.store.WriteTenant(t.Context(), "acme", datastore.Actor{ID: "test"}, func(tx datastore.TenantTx) error {
		_, err := tx.SetSubjectActive(t.Context(), eve, true)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	req := a.on(eve, pipeline, read, "")
	req.MinRevision = rev
	if d := a.check(t, "eve", req); !d.GetAllowed() {
		t.Errorf("reactivated eve = %v, want allowed", d)
	}

	// Ivan's tenant was provisioned through another replica, and this one
	// has not loaded it yet.
	if _, _, err := a.store.EnsureTenant(t.Context(), "initech", nil, datastore.Actor{ID: "test"}); err != nil {
		t.Fatal(err)
	}
	mine := &latchkeyv1.CheckRequest{Tenant: "initech", Subject: subject(ivan), Kind: pipeline, Action: read}
	if d := a.check(t, "ivan", mine); !d.GetAllowed() {
		t.Errorf("ivan in a tenant loaded on demand = %v, want allowed", d)
	}
}
