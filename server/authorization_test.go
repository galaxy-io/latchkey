package server_test

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

var (
	read   = latchkeyv1.Action_ACTION_READ
	update = latchkeyv1.Action_ACTION_UPDATE
)

// pipelineCheck asks whether subject may act on pipeline id in acme.
func pipelineCheck(subject *latchkeyv1.Subject, action latchkeyv1.Action, id string) *latchkeyv1.CheckRequest {
	return &latchkeyv1.CheckRequest{Tenant: "acme", Subject: subject, Kind: "filament.pipeline", Action: action, ResourceId: id}
}

func check(t *testing.T, a api, req *latchkeyv1.CheckRequest) *latchkeyv1.CheckResponse {
	t.Helper()
	resp, err := a.authz.Check(t.Context(), as("filament", req))
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	return resp.Msg
}

func explain(t *testing.T, a api, token string, req *latchkeyv1.ExplainAccessRequest) *latchkeyv1.ExplainAccessResponse {
	t.Helper()
	resp, err := a.authz.ExplainAccess(t.Context(), as(token, req))
	if err != nil {
		t.Fatalf("ExplainAccess: %v", err)
	}
	return resp.Msg
}

// Domain owners check any subject. Explaining access is for a tenant's
// Admin about anyone in it, and for any active subject about itself.
func TestAuthorizationRules(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	addSubject(t, a, user("carol"), "", "")
	if _, err := a.subjects.SetSubjectActive(ctx, as("alice", &latchkeyv1.SetSubjectActiveRequest{Tenant: "acme", Subject: user("carol")})); err != nil {
		t.Fatal(err)
	}

	checkCall := func(token string) error {
		_, err := a.authz.Check(ctx, as(token, pipelineCheck(user("bob"), read, "")))
		return err
	}
	batchCall := func(token string) error {
		_, err := a.authz.CheckBatch(ctx, as(token, &latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{pipelineCheck(user("bob"), read, "")}}))
		return err
	}
	explainCall := func(tenant string, subject *latchkeyv1.Subject) func(string) error {
		return func(token string) error {
			_, err := a.authz.ExplainAccess(ctx, as(token, &latchkeyv1.ExplainAccessRequest{Tenant: tenant, Subject: subject}))
			return err
		}
	}
	for _, tc := range []struct {
		name  string
		call  func(token string) error
		token string
		want  connect.Code
	}{
		{"owner checks", checkCall, "filament", 0},
		{"another owner checks", checkCall, "alchemy", 0},
		{"operator checks", checkCall, "ops", connect.CodePermissionDenied},
		{"another service checks", checkCall, "mgmt", connect.CodePermissionDenied},
		{"admin checks", checkCall, "alice", connect.CodePermissionDenied},
		{"user checks", checkCall, "bob", connect.CodePermissionDenied},
		{"owner's id from a tenant checks", checkCall, "tenant-filament", connect.CodePermissionDenied},

		{"owner batch checks", batchCall, "filament", 0},
		{"admin batch checks", batchCall, "alice", connect.CodePermissionDenied},
		{"user batch checks", batchCall, "bob", connect.CodePermissionDenied},
		{"operator batch checks", batchCall, "ops", connect.CodePermissionDenied},

		{"admin explains another", explainCall("acme", user("bob")), "alice", 0},
		{"admin explains itself", explainCall("acme", user("alice")), "alice", 0},
		{"user explains itself", explainCall("acme", user("bob")), "bob", 0},
		{"user explains another", explainCall("acme", user("alice")), "bob", connect.CodePermissionDenied},
		{"user explains itself as a service", explainCall("acme", service("bob")), "bob", connect.CodePermissionDenied},
		{"inactive user explains itself", explainCall("acme", user("carol")), "carol", connect.CodePermissionDenied},
		{"admin of another tenant", explainCall("acme", user("alice")), "alice-globex", connect.CodePermissionDenied},
		{"admin names another tenant", explainCall("globex", user("alice")), "alice", connect.CodePermissionDenied},
		{"owner explains", explainCall("acme", user("bob")), "filament", connect.CodePermissionDenied},
		{"operator explains", explainCall("acme", user("bob")), "ops", connect.CodePermissionDenied},
		{"unknown service in the tenant explains itself", explainCall("acme", service("filament")), "tenant-filament", connect.CodePermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := codeOf(tc.call(tc.token)); got != tc.want {
				t.Errorf("code = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCheck(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	addSubject(t, a, user("carol"), "", "")
	deactivated, err := a.subjects.SetSubjectActive(ctx, as("alice", &latchkeyv1.SetSubjectActiveRequest{Tenant: "acme", Subject: user("carol")}))
	if err != nil {
		t.Fatal(err)
	}
	rev := deactivated.Msg.GetRevision()
	instance := listKinds(t, a, &latchkeyv1.ListKindsRequest{}).GetInstanceRevision()

	aliceUpdates := check(t, a, pipelineCheck(user("alice"), update, "abc123"))
	if !aliceUpdates.GetAllowed() || aliceUpdates.GetBindingId() == "" || aliceUpdates.GetRevision() != rev || aliceUpdates.GetInstanceRevision() != instance {
		t.Errorf("admin update = %v, want allowed by a binding at revisions %d and %d", aliceUpdates, rev, instance)
	}
	for name, tc := range map[string]struct {
		req    *latchkeyv1.CheckRequest
		reason latchkeyv1.DenyReason
	}{
		"a new user updates":     {pipelineCheck(user("bob"), update, "abc123"), latchkeyv1.DenyReason_DENY_REASON_NO_BINDING},
		"an unknown service":     {pipelineCheck(service("stranger"), read, ""), latchkeyv1.DenyReason_DENY_REASON_SUBJECT_UNKNOWN},
		"an inactive user":       {pipelineCheck(user("carol"), read, ""), latchkeyv1.DenyReason_DENY_REASON_SUBJECT_INACTIVE},
		"impersonating a writer": {withActor(pipelineCheck(user("alice"), update, "abc123"), user("staff")), latchkeyv1.DenyReason_DENY_REASON_IMPERSONATION_NOT_ALLOWED},
	} {
		t.Run(name, func(t *testing.T) {
			got := check(t, a, tc.req)
			if got.GetAllowed() || got.GetReason() != tc.reason || got.GetBindingId() != "" || got.GetRevision() != rev {
				t.Errorf("got %v, want a deny for %v at revision %d", got, tc.reason, rev)
			}
		})
	}

	// A user never seen reads through Everyone, and is saved just in
	// time, in the background.
	if got := check(t, a, pipelineCheck(user("newbie"), read, "")); !got.GetAllowed() {
		t.Errorf("a new user's read = %v, want allowed", got)
	}
	if got := check(t, a, withActor(pipelineCheck(user("alice"), read, ""), user("staff"))); !got.GetAllowed() {
		t.Errorf("an impersonated read = %v, want allowed", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		tenant, err := a.store.LoadTenant(ctx, "acme")
		if err != nil {
			t.Fatal(err)
		}
		if r, ok := tenant.Subjects[engine.Subject{Type: engine.User, ID: "newbie"}]; ok {
			if r.Source != engine.SubjectJIT || !r.Active || tenant.Revision != rev {
				t.Errorf("saved %+v at revision %d, want an active jit user and no revision bump", r, tenant.Revision)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the new user was not saved")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func withActor(req *latchkeyv1.CheckRequest, actor *latchkeyv1.Subject) *latchkeyv1.CheckRequest {
	req.Actor = actor
	return req
}

func TestCheckErrors(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	if _, err := a.domains.RetireKind(ctx, as("ops", &latchkeyv1.RetireKindRequest{Kind: "filament.run"})); err != nil {
		t.Fatal(err)
	}
	checkErr := func(req *latchkeyv1.CheckRequest) error {
		_, err := a.authz.Check(ctx, as("filament", req))
		return err
	}
	for _, tc := range []struct {
		name string
		err  error
		want connect.Code
	}{
		{"unprovisioned tenant", checkErr(&latchkeyv1.CheckRequest{Tenant: "initech", Subject: user("bob"), Kind: "filament.pipeline", Action: read}), connect.CodeNotFound},
		{"unknown kind", checkErr(&latchkeyv1.CheckRequest{Tenant: "acme", Subject: user("bob"), Kind: "filament.nope", Action: read}), connect.CodeInvalidArgument},
		{"retired kind", checkErr(&latchkeyv1.CheckRequest{Tenant: "acme", Subject: user("bob"), Kind: "filament.run", Action: read}), connect.CodeFailedPrecondition},
		{"unsupported action", checkErr(&latchkeyv1.CheckRequest{Tenant: "acme", Subject: user("bob"), Kind: "filament.pipeline", Action: latchkeyv1.Action_ACTION_USE, ResourceId: "x"}), connect.CodeInvalidArgument},
		{"missing resource id", checkErr(pipelineCheck(user("bob"), update, "")), connect.CodeInvalidArgument},
		{"no action", checkErr(pipelineCheck(user("bob"), latchkeyv1.Action_ACTION_UNSPECIFIED, "")), connect.CodeInvalidArgument},
		{"no subject", checkErr(pipelineCheck(nil, read, "")), connect.CodeInvalidArgument},
		{"untyped actor", checkErr(withActor(pipelineCheck(user("bob"), read, ""), &latchkeyv1.Subject{Id: "staff"})), connect.CodeInvalidArgument},
	} {
		if got := codeOf(tc.err); got != tc.want {
			t.Errorf("%s: code = %v (%v), want %v", tc.name, got, tc.err, tc.want)
		}
	}
}

// A caller that passes the revision its write returned reads that write,
// even when the write reached the database some other way.
func TestCheckReadsItsWrites(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()

	// A grant made around the server, as through another replica.
	rev, err := a.store.WriteTenant(ctx, "acme", datastore.Actor{ID: "elsewhere"}, func(tx datastore.TenantTx) error {
		if _, err := tx.AddSubject(ctx, datastore.SubjectSpec{Subject: engine.Subject{Type: engine.User, ID: "bob"}}); err != nil {
			return err
		}
		_, err := tx.CreateBinding(ctx, datastore.BindingSpec{Role: "creator", MemberType: engine.MemberUser, MemberID: "bob"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := check(t, a, pipelineCheck(user("bob"), update, "abc123")); got.GetAllowed() || got.GetRevision() >= rev {
		t.Fatalf("before reading it, got %v; want the old revision's deny", got)
	}
	req := pipelineCheck(user("bob"), update, "abc123")
	req.MinRevision = rev
	if got := check(t, a, req); !got.GetAllowed() || got.GetRevision() != rev {
		t.Errorf("with min_revision %d, got %v", rev, got)
	}

	// A kind registered around the server.
	instanceRev, err := a.store.WriteInstance(ctx, datastore.Actor{ID: "elsewhere"}, func(tx datastore.InstanceTx) error {
		_, _, err := tx.RegisterDomain(ctx, datastore.DomainSpec{Name: "filament", Version: "2.0.0", Kinds: []engine.Kind{
			{Name: "filament.connection", Actions: []engine.Action{engine.Read}},
		}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	conn := &latchkeyv1.CheckRequest{Tenant: "acme", Subject: user("bob"), Kind: "filament.connection", Action: read, MinInstanceRevision: instanceRev}
	if got := check(t, a, conn); !got.GetAllowed() || got.GetInstanceRevision() != instanceRev {
		t.Errorf("with min_instance_revision %d, got %v", instanceRev, got)
	}
}

func TestCheckBatch(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	batch := func(checks ...*latchkeyv1.CheckRequest) (*latchkeyv1.CheckBatchResponse, error) {
		resp, err := a.authz.CheckBatch(ctx, as("filament", &latchkeyv1.CheckBatchRequest{Checks: checks}))
		if err != nil {
			return nil, err
		}
		return resp.Msg, nil
	}
	got, err := batch(
		pipelineCheck(user("alice"), update, "abc123"),
		pipelineCheck(user("bob"), update, "abc123"),
		pipelineCheck(user("bob"), read, ""),
	)
	if err != nil {
		t.Fatal(err)
	}
	var allowed []bool
	for _, r := range got.GetResults() {
		allowed = append(allowed, r.GetAllowed())
		if r.GetRevision() != got.GetRevision() || r.GetInstanceRevision() != got.GetInstanceRevision() {
			t.Errorf("result %v is not at the batch's revisions %d and %d", r, got.GetRevision(), got.GetInstanceRevision())
		}
	}
	if !slices.Equal(allowed, []bool{true, false, true}) || got.GetRevision() == 0 {
		t.Errorf("batch = %v", got)
	}

	tooMany := make([]*latchkeyv1.CheckRequest, 1001)
	for i := range tooMany {
		tooMany[i] = pipelineCheck(user("bob"), read, "")
	}
	other := pipelineCheck(user("bob"), read, "")
	other.Tenant = "globex"
	for name, checks := range map[string][]*latchkeyv1.CheckRequest{
		"no checks":       nil,
		"too many checks": tooMany,
		"two tenants":     {pipelineCheck(user("bob"), read, ""), other},
		"one bad check":   {pipelineCheck(user("bob"), read, ""), pipelineCheck(user("bob"), update, "")},
	} {
		if _, err := batch(checks...); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: code = %v, want invalid_argument", name, codeOf(err))
		}
	}
}

func TestExplainAccess(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	addSubject(t, a, user("bob"), "Bob", "")
	group, err := a.groups.CreateGroup(ctx, as("alice", &latchkeyv1.CreateGroupRequest{Tenant: "acme", Name: "data-eng"}))
	if err != nil {
		t.Fatal(err)
	}
	groupID := group.Msg.GetGroup().GetId()
	if _, err := a.groups.AddMembers(ctx, as("alice", &latchkeyv1.AddMembersRequest{Tenant: "acme", GroupId: groupID, Subjects: []*latchkeyv1.Subject{user("bob")}})); err != nil {
		t.Fatal(err)
	}
	bound, err := a.bindings.CreateBinding(ctx, as("alice", &latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "creator", Member: groupMember(groupID), Scope: resourceScope("filament.pipeline", "abc123"),
	}))
	if err != nil {
		t.Fatal(err)
	}

	// Bob asks about himself, with one decision.
	got := explain(t, a, "bob", &latchkeyv1.ExplainAccessRequest{
		Tenant: "acme", Subject: user("bob"), Kind: "filament.pipeline", Action: update, ResourceId: "abc123",
	})
	if !got.GetSubjectKnown() || got.GetSubject().GetDisplayName() != "Bob" || got.GetRevision() != bound.Msg.GetRevision() || got.GetInstanceRevision() == 0 {
		t.Errorf("explanation = %v", got)
	}
	if len(got.GetGroupIds()) != 2 || !slices.Contains(got.GetGroupIds(), groupID) {
		t.Errorf("groups = %v, want Everyone and data-eng", got.GetGroupIds())
	}
	var viaGroup []string
	roles := map[string]string{}
	for _, eb := range got.GetBindings() {
		viaGroup = append(viaGroup, eb.GetViaGroupId())
		roles[eb.GetBinding().GetId()] = eb.GetBinding().GetRole()
	}
	if len(got.GetBindings()) != 2 || roles[bound.Msg.GetBinding().GetId()] != "creator" || !slices.Contains(viaGroup, groupID) {
		t.Errorf("bindings = %v, want viewer through Everyone and creator through data-eng", got.GetBindings())
	}
	if d := got.GetDecision(); !d.GetAllowed() || d.GetBindingId() != bound.Msg.GetBinding().GetId() {
		t.Errorf("decision = %v, want allowed by %s", d, bound.Msg.GetBinding().GetId())
	}

	// An id that matches no one is reported unknown, and is still evaluated
	// as a new user would be.
	unknown := explain(t, a, "alice", &latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: user("b0b"), Kind: "filament.pipeline", Action: read})
	if unknown.GetSubjectKnown() || unknown.GetSubject() != nil || len(unknown.GetGroupIds()) != 1 || !unknown.GetDecision().GetAllowed() {
		t.Errorf("unknown subject = %v", unknown)
	}

	explainErr := func(req *latchkeyv1.ExplainAccessRequest) error {
		_, err := a.authz.ExplainAccess(ctx, as("alice", req))
		return err
	}
	for _, tc := range []struct {
		name string
		err  error
		want connect.Code
	}{
		{"kind without action", explainErr(&latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: user("bob"), Kind: "filament.pipeline"}), connect.CodeInvalidArgument},
		{"action without kind", explainErr(&latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: user("bob"), Action: read}), connect.CodeInvalidArgument},
		{"unknown kind", explainErr(&latchkeyv1.ExplainAccessRequest{Tenant: "acme", Subject: user("bob"), Kind: "filament.nope", Action: read}), connect.CodeInvalidArgument},
		{"no subject", explainErr(&latchkeyv1.ExplainAccessRequest{Tenant: "acme"}), connect.CodeInvalidArgument},
	} {
		if got := codeOf(tc.err); got != tc.want {
			t.Errorf("%s: code = %v (%v), want %v", tc.name, got, tc.err, tc.want)
		}
	}
}
