package server_test

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

func listAudit(t *testing.T, a api, token string, req *latchkeyv1.ListAuditEntriesRequest) *latchkeyv1.ListAuditEntriesResponse {
	t.Helper()
	resp, err := a.audit.ListAuditEntries(t.Context(), as(token, req))
	if err != nil {
		t.Fatalf("ListAuditEntries: %v", err)
	}
	return resp.Msg
}

func operations(entries []*latchkeyv1.AuditEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.GetOperation()
	}
	return out
}

// A tenant's Admin reads the tenant's log. An operator reads the
// instance-level log, asked for by naming no tenant, and no tenant's.
func TestAuditRules(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	list := func(tenant string) func(string) error {
		return func(token string) error {
			_, err := a.audit.ListAuditEntries(ctx, as(token, &latchkeyv1.ListAuditEntriesRequest{Tenant: tenant}))
			return err
		}
	}
	for _, tc := range []struct {
		name  string
		call  func(string) error
		token string
		want  connect.Code
	}{
		{"admin reads its tenant", list("acme"), "alice", 0},
		{"member reads its tenant", list("acme"), "bob", connect.CodePermissionDenied},
		{"admin of another tenant", list("acme"), "alice-globex", connect.CodePermissionDenied},
		{"admin names another tenant", list("globex"), "alice", connect.CodePermissionDenied},
		{"operator reads a tenant", list("acme"), "ops", connect.CodePermissionDenied},
		{"owner reads a tenant", list("acme"), "filament", connect.CodePermissionDenied},

		{"operator reads the instance", list(""), "ops", 0},
		{"admin reads the instance", list(""), "alice", connect.CodePermissionDenied},
		{"owner reads the instance", list(""), "filament", connect.CodePermissionDenied},
		{"directory owner reads the instance", list(""), "mgmt", connect.CodePermissionDenied},
		{"operator's id from a tenant", list(""), "tenant-ops", connect.CodePermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := codeOf(tc.call(tc.token)); got != tc.want {
				t.Errorf("code = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestListAuditEntries(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	added := addSubject(t, a, user("bob"), "Bob", "")
	applyChanges(t, a, upsertSubject(1, user("dana"), "Dana", true))

	all := listAudit(t, a, "alice", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme"})
	wantOps := []string{"subject.create", "subject.create", "binding.create", "subject.create", "binding.create", "group.create"}
	if got := operations(all.GetEntries()); !slices.Equal(got, wantOps) || all.GetPagination().GetTotal() != int32(len(wantOps)) {
		t.Fatalf("entries = %v of %d, want %v newest first", got, all.GetPagination().GetTotal(), wantOps)
	}
	dana, bob := all.GetEntries()[0], all.GetEntries()[1]
	if dana.GetActor() != "directory" || dana.GetTenant() != "acme" || dana.GetAfter().GetFields()["source"].GetStringValue() != "directory" {
		t.Errorf("directory entry = %v", dana)
	}
	after := bob.GetAfter().GetFields()
	if bob.GetActor() != "user:alice" || bob.GetRevision() != added.GetRevision() || bob.GetBefore() != nil ||
		after["id"].GetStringValue() != "bob" || after["type"].GetStringValue() != "user" || after["display_name"].GetStringValue() != "Bob" ||
		!after["active"].GetBoolValue() || bob.GetId() == "" || bob.GetCreatedAt().AsTime().IsZero() {
		t.Errorf("admin entry = %v", bob)
	}

	byActor := listAudit(t, a, "alice", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Actor: "user:alice"})
	if got := operations(byActor.GetEntries()); !slices.Equal(got, []string{"subject.create"}) {
		t.Errorf("by actor = %v", got)
	}
	byEntity := listAudit(t, a, "alice", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Entity: "binding"})
	if got := operations(byEntity.GetEntries()); !slices.Equal(got, []string{"binding.create", "binding.create"}) || byEntity.GetPagination().GetTotal() != 2 {
		t.Errorf("by entity = %v", got)
	}
	future := listAudit(t, a, "alice", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Since: timestamppb.New(time.Now().Add(time.Hour))})
	if len(future.GetEntries()) != 0 || future.GetPagination().GetTotal() != 0 {
		t.Errorf("since the future = %v", future)
	}
	past := listAudit(t, a, "alice", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Since: dana.GetCreatedAt()})
	if got := operations(past.GetEntries()); len(got) == 0 || got[0] != "subject.create" {
		t.Errorf("since the newest = %v", got)
	}

	// Pages walk the log newest first.
	page := listAudit(t, a, "alice", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Pagination: &latchkeyv1.PaginationRequest{PageSize: 4}})
	if len(page.GetEntries()) != 4 || page.GetPagination().NextCursor == nil || page.GetPagination().PreviousCursor != nil {
		t.Fatalf("first page = %v", page)
	}
	next := listAudit(t, a, "alice", &latchkeyv1.ListAuditEntriesRequest{Tenant: "acme", Pagination: &latchkeyv1.PaginationRequest{
		PageSize: 4, Cursor: page.GetPagination().NextCursor,
	}})
	if got := operations(next.GetEntries()); !slices.Equal(got, wantOps[4:]) || next.GetPagination().NextCursor != nil {
		t.Errorf("second page = %v, want %v", got, wantOps[4:])
	}

	// The instance log holds the domain and kind writes, and no tenant's.
	instance := listAudit(t, a, "ops", &latchkeyv1.ListAuditEntriesRequest{Pagination: &latchkeyv1.PaginationRequest{PageSize: 100}})
	if got := operations(instance.GetEntries()); !slices.Contains(got, "kind.upsert") || !slices.Contains(got, "domain.owner") {
		t.Errorf("instance entries = %v", got)
	}
	for _, e := range instance.GetEntries() {
		if e.GetTenant() != "" {
			t.Errorf("instance log holds %s's %s", e.GetTenant(), e.GetOperation())
		}
	}
	if last := instance.GetEntries()[len(instance.GetEntries())-1]; last.GetOperation() != "domain.owner" || last.GetActor() != "config" {
		t.Errorf("oldest instance entry = %v, want the configured owners", last)
	}

	for name, req := range map[string]*latchkeyv1.ListAuditEntriesRequest{
		"bad cursor": {Tenant: "acme", Pagination: &latchkeyv1.PaginationRequest{Cursor: proto.String("not a cursor")}},
		"bad since":  {Tenant: "acme", Since: &timestamppb.Timestamp{Seconds: -1 << 62}},
	} {
		if _, err := a.audit.ListAuditEntries(ctx, as("alice", req)); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: code = %v, want invalid_argument", name, codeOf(err))
		}
	}
}
