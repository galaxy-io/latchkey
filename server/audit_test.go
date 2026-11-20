package server_test

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

func (m *management) listAudit(t *testing.T, token string, req *latchkeyv1.ListAuditEntriesRequest) (*latchkeyv1.ListAuditEntriesResponse, error) {
	t.Helper()
	resp, err := m.audit.ListAuditEntries(t.Context(), as(token, req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

// TestAuditRules is security.mdx's "Tenant Admin: read its audit log" and
// "Operator: read the instance-level audit log", for every kind of caller.
// An operator does not read a tenant's log, and a tenant's Admin does not
// read the instance's.
func TestAuditRules(t *testing.T) {
	m := seedManagement(t)
	for _, c := range []struct {
		token, why string
		tenant     string
		want       connect.Code
	}{
		{"derek", "acme's Admin reads acme's log", "acme", 0},
		{"derek-as-staff", "staff acting as acme's Admin read acme's log", "acme", 0},
		{"bob", "a user who is not an Admin", "acme", connect.CodePermissionDenied},
		{"eve", "a deactivated Admin whose token still works", "acme", connect.CodePermissionDenied},
		{"alice", "a user acme has never seen", "acme", connect.CodePermissionDenied},
		{"ivan", "another tenant's user", "acme", connect.CodePermissionDenied},
		{"ops", "an operator, for a tenant's log", "acme", connect.CodePermissionDenied},
		{"filament", "a domain owner, for a tenant's log", "acme", connect.CodePermissionDenied},
		{"tenant-ops", "an operator's id from inside acme", "acme", connect.CodePermissionDenied},
		{"", "no token", "acme", connect.CodeUnauthenticated},

		{"ops", "an operator reads the instance's log", "", 0},
		{"filament", "a domain owner, for the instance's log", "", connect.CodePermissionDenied},
		{"derek", "acme's Admin, for the instance's log", "", connect.CodePermissionDenied},
		{"tenant-ops", "an operator's id from inside acme, for the instance's log", "", connect.CodePermissionDenied},
		{"", "no token, for the instance's log", "", connect.CodeUnauthenticated},
	} {
		t.Run(c.why, func(t *testing.T) {
			_, err := m.listAudit(t, c.token, &latchkeyv1.ListAuditEntriesRequest{Tenant: c.tenant})
			if got := codeOf(err); got != c.want {
				t.Errorf("code = %v, want %v", got, c.want)
			}
		})
	}
}

// An operator reads no tenant's log, even one whose service identity is an
// Admin there: the rule refuses it before the Admin check runs.
func TestAuditOperatorStaysOutOfTenants(t *testing.T) {
	m := seedManagement(t)
	m.storeWrite(t, func(tx datastore.TenantTx) error {
		if _, err := tx.AddSubject(t.Context(), datastore.SubjectSpec{Subject: ops}); err != nil {
			return err
		}
		_, err := tx.CreateBinding(t.Context(), datastore.BindingSpec{Role: "admin", MemberType: engine.MemberService, MemberID: ops.ID})
		return err
	})
	if _, err := m.listAudit(t, "ops", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme"}); codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("the operator, an Admin of acme, from outside acme: %v, want PermissionDenied", err)
	}
	// From inside acme the same identity is acme's Admin like any other.
	if _, err := m.listAudit(t, "tenant-ops", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme"}); err != nil {
		t.Errorf("the same service from inside acme: %v", err)
	}
}

// Whether the caller is acme's Admin is read with the log, in one
// transaction, so a revocation another replica wrote counts at once.
func TestAuditReadsAdminFromTheDatabase(t *testing.T) {
	m := seedManagement(t)
	m.storeWrite(t, func(tx datastore.TenantTx) error {
		if _, err := tx.SetSubjectActive(t.Context(), eve, true); err != nil {
			return err
		}
		_, err := tx.SetSubjectActive(t.Context(), derek, false)
		return err
	})
	if _, err := m.listAudit(t, "derek", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme"}); codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("derek, just deactivated: %v, want PermissionDenied", err)
	}
	if _, err := m.listAudit(t, "eve", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme"}); err != nil {
		t.Errorf("eve, just reactivated: %v", err)
	}
}

func TestAuditTenantNotProvisioned(t *testing.T) {
	m := seedManagement(t)
	if _, err := m.listAudit(t, "ivan", &latchkeyv1.ListAuditEntriesRequest{Tenant: "initech"}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("initech's log before initech exists: %v, want NotFound", err)
	}
}

// The log's entries, filters, order and pages, and that a tenant's log and
// the instance's never mix.
func TestAuditEntries(t *testing.T) {
	m := seedManagement(t)
	ctx := t.Context()
	created, err := m.bindings.CreateBinding(ctx, as("derek", &latchkeyv1.CreateBindingRequest{
		Tenant: "acme", Role: "editor", Member: memberSubject(bob), Scope: resourceScope(pipeline, "p7"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.store.WriteTenant(ctx, "acme", datastore.Actor{ID: "user:derek", Impersonator: "staff:sam"}, func(tx datastore.TenantTx) error {
		_, err := tx.AddSubject(ctx, datastore.SubjectSpec{Subject: engine.Subject{Type: engine.User, ID: "nina"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	all, err := m.listAudit(t, "derek", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	entries := all.GetEntries()
	if len(entries) < 3 || int(all.GetPagination().GetTotal()) != len(entries) {
		t.Fatalf("acme's log = %d entries, total %d", len(entries), all.GetPagination().GetTotal())
	}
	for i, e := range entries {
		if e.GetTenant() != "acme" || e.GetId() == "" || !e.GetCreatedAt().IsValid() {
			t.Errorf("entry %d = %v", i, e)
		}
		if i > 0 && e.GetCreatedAt().AsTime().After(entries[i-1].GetCreatedAt().AsTime()) {
			t.Errorf("entry %d is newer than entry %d", i, i-1)
		}
	}
	newest := entries[0]
	if newest.GetOperation() != "subject.create" || newest.GetActor() != "user:derek" || newest.GetImpersonator() != "staff:sam" ||
		newest.GetAfter().GetFields()["id"].GetStringValue() != "nina" || newest.GetBefore() != nil {
		t.Errorf("newest entry = %v", newest)
	}
	grant := entries[1]
	if grant.GetOperation() != "binding.create" || grant.GetRevision() != created.Msg.GetRevision() ||
		grant.GetAfter().GetFields()["id"].GetStringValue() != created.Msg.GetBinding().GetId() {
		t.Errorf("the grant's entry = %v, want binding.create at %d", grant, created.Msg.GetRevision())
	}

	ops := func(resp *latchkeyv1.ListAuditEntriesResponse) []string {
		var out []string
		for _, e := range resp.GetEntries() {
			out = append(out, e.GetOperation())
		}
		return out
	}
	for name, c := range map[string]struct {
		req  *latchkeyv1.ListAuditEntriesRequest
		want func(op string) bool
	}{
		"bindings": {&latchkeyv1.ListAuditEntriesRequest{Entity: "binding"}, func(op string) bool { return op == "binding.create" }},
		"by derek": {&latchkeyv1.ListAuditEntriesRequest{Actor: "user:derek"}, func(op string) bool { return op == "binding.create" || op == "subject.create" }},
	} {
		c.req.Tenant = "acme"
		resp, err := m.listAudit(t, "derek", c.req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := ops(resp)
		if len(got) == 0 || slices.ContainsFunc(got, func(op string) bool { return !c.want(op) }) {
			t.Errorf("%s: %v", name, got)
		}
	}
	// Writes close together can share the log's clock tick, so since the
	// newest may return older writes too, newest first, but none before it.
	since, err := m.listAudit(t, "derek", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Since: newest.GetCreatedAt()})
	if err != nil || len(since.GetEntries()) == 0 || since.GetEntries()[0].GetId() != newest.GetId() {
		t.Errorf("since the newest = %v, %v", ops(since), err)
	}
	for _, e := range since.GetEntries() {
		if e.GetCreatedAt().AsTime().Before(newest.GetCreatedAt().AsTime()) {
			t.Errorf("since the newest returned %v", e)
		}
	}
	derekOnly, err := m.listAudit(t, "derek", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Actor: "user:derek"})
	if err != nil || !slices.Equal(ops(derekOnly), []string{"subject.create", "binding.create"}) {
		t.Errorf("derek's entries = %v, %v", ops(derekOnly), err)
	}

	page, err := m.listAudit(t, "derek", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Pagination: &latchkeyv1.PaginationRequest{PageSize: 1}})
	if err != nil || len(page.GetEntries()) != 1 || page.GetEntries()[0].GetId() != newest.GetId() || page.GetPagination().NextCursor == nil {
		t.Errorf("first page of 1 = %v, %v", page, err)
	}
	if _, err := m.listAudit(t, "derek", &latchkeyv1.ListAuditEntriesRequest{
		Tenant: "acme", Since: &timestamppb.Timestamp{Seconds: 1, Nanos: -1},
	}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an invalid since: %v, want InvalidArgument", err)
	}
	future, err := m.listAudit(t, "derek", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Since: timestamppb.New(time.Now().Add(time.Hour))})
	if err != nil || len(future.GetEntries()) != 0 {
		t.Errorf("since an hour from now = %v, %v", future, err)
	}

	// Every instance entry, unfiltered, so a tenant's entry would show.
	instance, err := m.listAudit(t, "ops", &latchkeyv1.ListAuditEntriesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range instance.GetEntries() {
		if e.GetTenant() != "" {
			t.Errorf("a tenant's entry in the instance log: %v", e)
		}
		if e.GetOperation() == "kind.upsert" {
			kinds = append(kinds, e.GetAfter().GetFields()["name"].GetStringValue())
		}
	}
	for _, k := range []string{pipeline, run, legacy} {
		if !slices.Contains(kinds, k) {
			t.Errorf("the instance log's kinds %v lack %s", kinds, k)
		}
	}
}
