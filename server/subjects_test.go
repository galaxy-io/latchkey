package server_test

import (
	"slices"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// directoryGroup is the group seedDirectory adds.
const directoryGroup = "77777777-0000-0000-0000-000000000001"

// seedDirectory adds what directory sync would to acme: the user dana and
// the group Engineering, with dana in it. Then a write that changes nothing
// brings the server's snapshot up to them.
func seedDirectory(t *testing.T, a api) {
	t.Helper()
	a.exec(t, `INSERT INTO subjects (tenant_id, type, id, source, display_name, email) VALUES ('acme', 'user', 'dana', 'directory', 'Dana', 'dana@corp.example')`)
	a.exec(t, `INSERT INTO groups (tenant_id, id, name, source, external_id) VALUES ('acme', ?, 'Engineering', 'directory', 'ext-eng')`, directoryGroup)
	a.exec(t, `INSERT INTO group_members (tenant_id, group_id, subject_type, subject_id) VALUES ('acme', ?, 'user', 'dana')`, directoryGroup)
	a.exec(t, `UPDATE access_revision SET revision = revision + 1 WHERE tenant_id = 'acme'`)
	if _, err := a.subjects.SetSubjectActive(t.Context(), as("alice", &latchkeyv1.SetSubjectActiveRequest{
		Tenant: "acme", Subject: user("alice"), Active: true,
	})); err != nil {
		t.Fatal(err)
	}
}

func addSubject(t *testing.T, a api, s *latchkeyv1.Subject, displayName, email string) *latchkeyv1.AddSubjectResponse {
	t.Helper()
	resp, err := a.subjects.AddSubject(t.Context(), as("alice", &latchkeyv1.AddSubjectRequest{
		Tenant: "acme", Subject: s, DisplayName: displayName, Email: email,
	}))
	if err != nil {
		t.Fatalf("AddSubject(%s): %v", s.GetId(), err)
	}
	return resp.Msg
}

func listSubjects(t *testing.T, a api, req *latchkeyv1.ListSubjectsRequest) *latchkeyv1.ListSubjectsResponse {
	t.Helper()
	req.Tenant = "acme"
	resp, err := a.subjects.ListSubjects(t.Context(), as("alice", req))
	if err != nil {
		t.Fatal(err)
	}
	return resp.Msg
}

func subjectIDs(records []*latchkeyv1.SubjectRecord) []string {
	out := make([]string, len(records))
	for i, r := range records {
		out[i] = r.GetSubject().GetId()
	}
	return out
}

// Only an Admin of the tenant a request names, calling from inside it, may
// call SubjectService.
func TestSubjectRules(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	tenantAdminOnly(t, map[string]func(string) error{
		"add": func(token string) error {
			_, err := a.subjects.AddSubject(ctx, as(token, &latchkeyv1.AddSubjectRequest{Tenant: "acme", Subject: user("carol")}))
			return err
		},
		"get": func(token string) error {
			_, err := a.subjects.GetSubject(ctx, as(token, &latchkeyv1.GetSubjectRequest{Tenant: "acme", Subject: user("alice")}))
			return err
		},
		"list": func(token string) error {
			_, err := a.subjects.ListSubjects(ctx, as(token, &latchkeyv1.ListSubjectsRequest{Tenant: "acme"}))
			return err
		},
		"set active": func(token string) error {
			_, err := a.subjects.SetSubjectActive(ctx, as(token, &latchkeyv1.SetSubjectActiveRequest{Tenant: "acme", Subject: user("alice"), Active: true}))
			return err
		},
	})
	_, err := a.subjects.ListSubjects(ctx, as("alice", &latchkeyv1.ListSubjectsRequest{Tenant: "globex"}))
	if codeOf(err) != connect.CodePermissionDenied {
		t.Errorf("admin names another tenant: code = %v, want permission_denied", codeOf(err))
	}
}

func TestSubjects(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	before := listSubjects(t, a, &latchkeyv1.ListSubjectsRequest{})
	if got := subjectIDs(before.GetSubjects()); !slices.Equal(got, []string{"alice"}) {
		t.Fatalf("subjects = %v, want the first Admin", got)
	}

	added := addSubject(t, a, user("bob"), "Bob Builder", "bob@example.com")
	if added.GetRevision() <= before.GetRevision() {
		t.Errorf("add revision = %d, want above %d", added.GetRevision(), before.GetRevision())
	}
	if r := added.GetSubject(); r.GetSource() != latchkeyv1.SubjectSource_SUBJECT_SOURCE_MANUAL || !r.GetActive() || r.GetEmail() != "bob@example.com" {
		t.Errorf("added = %v, want an active manual subject with its email", r)
	}
	addSubject(t, a, service("ci-deployer"), "CI", "")
	addSubject(t, a, user("zed"), "Ada", "ada@corp.example")

	// The write is in the snapshot before AddSubject returns.
	got, err := a.subjects.GetSubject(ctx, as("alice", &latchkeyv1.GetSubjectRequest{Tenant: "acme", Subject: user("bob")}))
	if err != nil {
		t.Fatal(err)
	}
	if r := got.Msg.GetSubject(); r.GetDisplayName() != "Bob Builder" || r.GetEmail() != "bob@example.com" || r.GetSource() != latchkeyv1.SubjectSource_SUBJECT_SOURCE_MANUAL {
		t.Errorf("bob = %v", r)
	}

	// By display name, or id where there is none, ignoring case.
	all := listSubjects(t, a, &latchkeyv1.ListSubjectsRequest{})
	if got := subjectIDs(all.GetSubjects()); !slices.Equal(got, []string{"zed", "alice", "bob", "ci-deployer"}) {
		t.Errorf("subjects = %v", got)
	}
	if svc := all.GetSubjects()[3].GetSubject(); svc.GetType() != latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE {
		t.Errorf("ci-deployer = %v, want a service", svc)
	}
	for search, want := range map[string][]string{
		"EXAMPLE": {"zed", "bob"}, // email
		"ada":     {"zed"},        // display name
		"deploy":  {"ci-deployer"},
		" Bob ":   {"bob"},
		"nobody":  {},
	} {
		if got := subjectIDs(listSubjects(t, a, &latchkeyv1.ListSubjectsRequest{Search: search}).GetSubjects()); !slices.Equal(got, want) {
			t.Errorf("search %q = %v, want %v", search, got, want)
		}
	}
	page := listSubjects(t, a, &latchkeyv1.ListSubjectsRequest{Pagination: &latchkeyv1.PaginationRequest{PageSize: 2, Cursor: proto.String(encodeOffset(2))}})
	if got := subjectIDs(page.GetSubjects()); !slices.Equal(got, []string{"bob", "ci-deployer"}) || page.GetPagination().GetTotal() != 4 {
		t.Errorf("second page = %v of %d", got, page.GetPagination().GetTotal())
	}

	deactivated, err := a.subjects.SetSubjectActive(ctx, as("alice", &latchkeyv1.SetSubjectActiveRequest{Tenant: "acme", Subject: user("bob")}))
	if err != nil {
		t.Fatal(err)
	}
	if deactivated.Msg.GetSubject().GetActive() || deactivated.Msg.GetRevision() <= all.GetRevision() {
		t.Errorf("deactivated = %v", deactivated.Msg)
	}
	got, err = a.subjects.GetSubject(ctx, as("alice", &latchkeyv1.GetSubjectRequest{Tenant: "acme", Subject: user("bob")}))
	if err != nil {
		t.Fatal(err)
	}
	if got.Msg.GetSubject().GetActive() || got.Msg.GetRevision() != deactivated.Msg.GetRevision() {
		t.Errorf("bob after deactivating = %v", got.Msg)
	}
}

func TestSubjectErrors(t *testing.T) {
	a := startTenant(t)
	ctx := t.Context()
	seedDirectory(t, a)

	// A directory subject reads like any other.
	dana, err := a.subjects.GetSubject(ctx, as("alice", &latchkeyv1.GetSubjectRequest{Tenant: "acme", Subject: user("dana")}))
	if err != nil {
		t.Fatal(err)
	}
	if r := dana.Msg.GetSubject(); r.GetSource() != latchkeyv1.SubjectSource_SUBJECT_SOURCE_DIRECTORY || r.GetDisplayName() != "Dana" {
		t.Errorf("dana = %v", r)
	}

	add := func(s *latchkeyv1.Subject) error {
		_, err := a.subjects.AddSubject(ctx, as("alice", &latchkeyv1.AddSubjectRequest{Tenant: "acme", Subject: s}))
		return err
	}
	get := func(s *latchkeyv1.Subject) error {
		_, err := a.subjects.GetSubject(ctx, as("alice", &latchkeyv1.GetSubjectRequest{Tenant: "acme", Subject: s}))
		return err
	}
	setActive := func(s *latchkeyv1.Subject) error {
		_, err := a.subjects.SetSubjectActive(ctx, as("alice", &latchkeyv1.SetSubjectActiveRequest{Tenant: "acme", Subject: s}))
		return err
	}
	for _, tc := range []struct {
		name string
		err  error
		want connect.Code
	}{
		{"add one that exists", add(user("alice")), connect.CodeAlreadyExists},
		{"add a directory subject", add(user("dana")), connect.CodeAlreadyExists},
		{"add with no type", add(&latchkeyv1.Subject{Id: "x"}), connect.CodeInvalidArgument},
		{"add with no id", add(user("")), connect.CodeInvalidArgument},
		{"add nothing", add(nil), connect.CodeInvalidArgument},
		{"get an unknown subject", get(user("nobody")), connect.CodeNotFound},
		{"get a user as a service", get(service("alice")), connect.CodeNotFound},
		{"get with no type", get(&latchkeyv1.Subject{Id: "alice"}), connect.CodeInvalidArgument},
		{"deactivate an unknown subject", setActive(user("nobody")), connect.CodeNotFound},
		{"deactivate a directory subject", setActive(user("dana")), connect.CodeFailedPrecondition},
	} {
		if got := codeOf(tc.err); got != tc.want {
			t.Errorf("%s: code = %v (%v), want %v", tc.name, got, tc.err, tc.want)
		}
	}
}
