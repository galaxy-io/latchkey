package server_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
	"github.com/galaxy-io/latchkey/server"
)

// callers is the test authenticator: a bearer token is the caller's name.
type callers map[string]identity.Caller

func (c callers) Authenticate(_ context.Context, h http.Header) (identity.Caller, error) {
	caller, ok := c[strings.TrimPrefix(h.Get("Authorization"), "Bearer ")]
	if !ok {
		return identity.Caller{}, errors.New("unknown token")
	}
	return caller, nil
}

// The callers every test shares. filament and alchemy each own their domain,
// ops is the operator, mgmt is the directory owner, and alice is a user with
// no instance rights. The tenant-* callers carry a configured service's id
// from inside a tenant. bob and carol are other users in acme, and
// alice-globex is alice in another tenant.
var (
	filament = engine.Subject{Type: engine.Service, ID: "filament"}
	alchemy  = engine.Subject{Type: engine.Service, ID: "alchemy"}
	ops      = engine.Subject{Type: engine.Service, ID: "ops"}
	mgmt     = engine.Subject{Type: engine.Service, ID: "management"}
	alice    = engine.Subject{Type: engine.User, ID: "alice"}
	bob      = engine.Subject{Type: engine.User, ID: "bob"}
	carol    = engine.Subject{Type: engine.User, ID: "carol"}

	known = callers{
		"filament": {Subject: filament},
		"alchemy":  {Subject: alchemy},
		"ops":      {Subject: ops},
		"mgmt":     {Subject: mgmt},
		"alice":    {Subject: alice, Tenant: "acme"},
		"bob":      {Subject: bob, Tenant: "acme"},
		"carol":    {Subject: carol, Tenant: "acme"},

		"alice-globex": {Subject: alice, Tenant: "globex"},

		"tenant-filament": {Subject: filament, Tenant: "acme"},
		"tenant-ops":      {Subject: ops, Tenant: "acme"},
		"tenant-mgmt":     {Subject: mgmt, Tenant: "acme"},
	}
	authority = server.Authority{
		Owners:         map[string]engine.Subject{"filament": filament, "alchemy": alchemy},
		Operators:      []engine.Subject{ops},
		DirectoryOwner: &mgmt,
	}
)

type api struct {
	url      string
	domains  latchkeyv1connect.DomainServiceClient
	tenants  latchkeyv1connect.TenantServiceClient
	roles    latchkeyv1connect.RoleServiceClient
	subjects latchkeyv1connect.SubjectServiceClient
	groups   latchkeyv1connect.GroupServiceClient
	bindings latchkeyv1connect.BindingServiceClient
	authz    latchkeyv1connect.AuthorizationServiceClient
	dir      latchkeyv1connect.DirectoryServiceClient
	audit    latchkeyv1connect.AuditServiceClient
	store    *sqlite.Store
	path     string // the store's database file
}

// start serves the API over HTTP from a fresh SQLite store.
func start(t *testing.T) api {
	t.Helper()
	path := filepath.Join(t.TempDir(), "latchkey.db")
	store, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(t.Context(), store, known, authority)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.Mount(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return api{
		url:      ts.URL,
		domains:  latchkeyv1connect.NewDomainServiceClient(ts.Client(), ts.URL),
		tenants:  latchkeyv1connect.NewTenantServiceClient(ts.Client(), ts.URL),
		roles:    latchkeyv1connect.NewRoleServiceClient(ts.Client(), ts.URL),
		subjects: latchkeyv1connect.NewSubjectServiceClient(ts.Client(), ts.URL),
		groups:   latchkeyv1connect.NewGroupServiceClient(ts.Client(), ts.URL),
		bindings: latchkeyv1connect.NewBindingServiceClient(ts.Client(), ts.URL),
		authz:    latchkeyv1connect.NewAuthorizationServiceClient(ts.Client(), ts.URL),
		dir:      latchkeyv1connect.NewDirectoryServiceClient(ts.Client(), ts.URL),
		audit:    latchkeyv1connect.NewAuditServiceClient(ts.Client(), ts.URL),
		store:    store,
		path:     path,
	}
}

// exec runs SQL straight against the test database, for rows the API cannot
// write, such as the ones directory sync owns. The server sees them after
// its next reload of the tenant.
func (a api) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	dsn := (&url.URL{Scheme: "file", OmitHost: true, Path: a.path, RawQuery: url.Values{
		"_pragma": {"busy_timeout(5000)", "foreign_keys(1)"},
	}.Encode()}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// tenantAdminOnly checks that each call, made with a caller's token, is
// allowed for acme's Admin and denied to everyone else: a member who is not
// an Admin, the Admin's id from another tenant, the operator and a domain
// owner. An allowed call may still fail for its own reasons.
func tenantAdminOnly(t *testing.T, calls map[string]func(token string) error) {
	t.Helper()
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if code := codeOf(call("alice")); code == connect.CodePermissionDenied || code == connect.CodeUnauthenticated {
				t.Errorf("admin: code = %v, want allowed", code)
			}
			for _, token := range []string{"bob", "alice-globex", "ops", "filament", "tenant-filament"} {
				if code := codeOf(call(token)); code != connect.CodePermissionDenied {
					t.Errorf("%s: code = %v, want permission_denied", token, code)
				}
			}
		})
	}
}

// user and service build API subjects.
func user(id string) *latchkeyv1.Subject {
	return &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: id}
}

func service(id string) *latchkeyv1.Subject {
	return &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE, Id: id}
}

// as builds a request carrying the caller's token. An empty token sends none.
func as[T any](token string, msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	if token != "" {
		req.Header().Set("Authorization", "Bearer "+token)
	}
	return req
}

// codeOf is the error's Connect code, or 0 for no error.
func codeOf(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

// The kinds Filament pushes in these tests: a pipeline, and its child run.
func filamentKinds() []*latchkeyv1.Kind {
	return []*latchkeyv1.Kind{
		{
			Name: "filament.pipeline",
			Actions: []latchkeyv1.Action{
				latchkeyv1.Action_ACTION_READ, latchkeyv1.Action_ACTION_CREATE, latchkeyv1.Action_ACTION_UPDATE,
				latchkeyv1.Action_ACTION_DELETE, latchkeyv1.Action_ACTION_INVOKE,
			},
			ResourceScoped: true,
		},
		{
			Name:       "filament.run",
			Actions:    []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ},
			ParentKind: "filament.pipeline",
		},
	}
}

// encodeOffset builds the cursor for an offset, to jump straight to a page.
// It mirrors the server's encoding, which clients treat as opaque.
func encodeOffset(n int) string {
	return base64.StdEncoding.EncodeToString([]byte(strconv.Itoa(n)))
}

func register(t *testing.T, a api, token string, req *latchkeyv1.RegisterDomainRequest) *latchkeyv1.RegisterDomainResponse {
	t.Helper()
	resp, err := a.domains.RegisterDomain(t.Context(), as(token, req))
	if err != nil {
		t.Fatalf("RegisterDomain(%s): %v", req.GetDomain(), err)
	}
	return resp.Msg
}

func listKinds(t *testing.T, a api, req *latchkeyv1.ListKindsRequest) *latchkeyv1.ListKindsResponse {
	t.Helper()
	resp, err := a.domains.ListKinds(t.Context(), as("alice", req))
	if err != nil {
		t.Fatalf("ListKinds: %v", err)
	}
	return resp.Msg
}

func names(kinds []*latchkeyv1.Kind) []string {
	out := make([]string, len(kinds))
	for i, k := range kinds {
		out[i] = k.GetName()
	}
	return out
}

func TestRegisterDomain(t *testing.T) {
	a := start(t)
	push := &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.2.0", Kinds: filamentKinds()}

	first := register(t, a, "filament", push)
	if !first.GetChanged() || first.GetNewestVersion() != "v1.2.0" || first.GetInstanceRevision() == 0 {
		t.Fatalf("first push = %v, want changed at v1.2.0 with a revision", first)
	}

	// The replica that took the write serves it at once, at its revision.
	list := listKinds(t, a, &latchkeyv1.ListKindsRequest{})
	if got := names(list.GetKinds()); !slices.Equal(got, []string{"filament.pipeline", "filament.run"}) {
		t.Fatalf("kinds = %v", got)
	}
	if list.GetInstanceRevision() != first.GetInstanceRevision() {
		t.Errorf("list at revision %d, push returned %d", list.GetInstanceRevision(), first.GetInstanceRevision())
	}
	pipeline, run := list.GetKinds()[0], list.GetKinds()[1]
	if !pipeline.GetResourceScoped() || len(pipeline.GetActions()) != 5 || pipeline.GetRetired() {
		t.Errorf("pipeline = %v", pipeline)
	}
	if run.GetParentKind() != "filament.pipeline" || !slices.Equal(run.GetActions(), []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ}) {
		t.Errorf("run = %v", run)
	}

	// The same push again changes nothing and bumps nothing.
	again := register(t, a, "filament", push)
	if again.GetChanged() || again.GetInstanceRevision() != first.GetInstanceRevision() {
		t.Errorf("repeat push = %v, want unchanged at revision %d", again, first.GetInstanceRevision())
	}

	// An older build is ignored, even with a kind the newest build lacks.
	older := register(t, a, "filament", &latchkeyv1.RegisterDomainRequest{
		Domain: "filament", Version: "1.1.0",
		Kinds: []*latchkeyv1.Kind{{Name: "filament.legacy", Actions: []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ}}},
	})
	if older.GetChanged() || older.GetNewestVersion() != "v1.2.0" {
		t.Errorf("older push = %v, want unchanged with newest v1.2.0", older)
	}
}

func TestCallRules(t *testing.T) {
	a := start(t)
	register(t, a, "filament", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: filamentKinds()})

	registerDomain := func(domain string) func(string) error {
		return func(token string) error {
			_, err := a.domains.RegisterDomain(t.Context(), as(token, &latchkeyv1.RegisterDomainRequest{Domain: domain, Version: "1.0.0"}))
			return err
		}
	}
	listKinds := func(token string) error {
		_, err := a.domains.ListKinds(t.Context(), as(token, &latchkeyv1.ListKindsRequest{}))
		return err
	}
	retireKind := func(token string) error {
		_, err := a.domains.RetireKind(t.Context(), as(token, &latchkeyv1.RetireKindRequest{Kind: "filament.run"}))
		return err
	}
	restoreKind := func(token string) error {
		_, err := a.domains.RestoreKind(t.Context(), as(token, &latchkeyv1.RestoreKindRequest{Kind: "filament.run"}))
		return err
	}
	ensureTenant := func(token string) error {
		_, err := a.tenants.EnsureTenant(t.Context(), as(token, &latchkeyv1.EnsureTenantRequest{Tenant: "acme"}))
		return err
	}

	for _, tc := range []struct {
		name  string
		call  func(token string) error
		token string
		want  connect.Code // 0 means allowed
	}{
		{"no token", listKinds, "", connect.CodeUnauthenticated},
		{"unknown token", listKinds, "mallory", connect.CodeUnauthenticated},

		{"owner registers its domain", registerDomain("filament"), "filament", 0},
		{"another domain's owner", registerDomain("filament"), "alchemy", connect.CodePermissionDenied},
		{"unclaimed domain", registerDomain("unclaimed"), "filament", connect.CodePermissionDenied},
		{"operator registers", registerDomain("filament"), "ops", connect.CodePermissionDenied},
		{"user registers", registerDomain("filament"), "alice", connect.CodePermissionDenied},
		{"owner's id from a tenant registers", registerDomain("filament"), "tenant-filament", connect.CodePermissionDenied},

		{"anyone lists kinds", listKinds, "alice", 0},

		{"operator retires", retireKind, "ops", 0},
		{"operator restores", restoreKind, "ops", 0},
		{"owner retires", retireKind, "filament", connect.CodePermissionDenied},
		{"owner restores", restoreKind, "filament", connect.CodePermissionDenied},
		{"user retires", retireKind, "alice", connect.CodePermissionDenied},
		{"operator's id from a tenant retires", retireKind, "tenant-ops", connect.CodePermissionDenied},

		{"owner provisions a tenant", ensureTenant, "filament", 0},
		{"operator provisions a tenant", ensureTenant, "ops", 0},
		{"user provisions a tenant", ensureTenant, "alice", connect.CodePermissionDenied},
		{"owner's id from a tenant provisions", ensureTenant, "tenant-filament", connect.CodePermissionDenied},
		{"operator's id from a tenant provisions", ensureTenant, "tenant-ops", connect.CodePermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := codeOf(tc.call(tc.token)); got != tc.want {
				t.Errorf("code = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRetireAndRestoreKind(t *testing.T) {
	a := start(t)
	pushed := register(t, a, "filament", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: filamentKinds()})

	retired, err := a.domains.RetireKind(t.Context(), as("ops", &latchkeyv1.RetireKindRequest{Kind: "filament.run"}))
	if err != nil {
		t.Fatal(err)
	}
	if retired.Msg.GetInstanceRevision() <= pushed.GetInstanceRevision() {
		t.Errorf("retire returned revision %d, not past %d", retired.Msg.GetInstanceRevision(), pushed.GetInstanceRevision())
	}
	if got := names(listKinds(t, a, &latchkeyv1.ListKindsRequest{}).GetKinds()); !slices.Equal(got, []string{"filament.pipeline"}) {
		t.Errorf("kinds after retire = %v", got)
	}
	all := listKinds(t, a, &latchkeyv1.ListKindsRequest{IncludeRetired: true}).GetKinds()
	if len(all) != 2 || all[0].GetRetired() || !all[1].GetRetired() {
		t.Errorf("kinds with retired = %v, want run marked retired", all)
	}

	// Retiring a retired kind changes nothing.
	again, err := a.domains.RetireKind(t.Context(), as("ops", &latchkeyv1.RetireKindRequest{Kind: "filament.run"}))
	if err != nil || again.Msg.GetInstanceRevision() != retired.Msg.GetInstanceRevision() {
		t.Errorf("second retire = %v, %v; want revision %d", again, err, retired.Msg.GetInstanceRevision())
	}

	if _, err := a.domains.RestoreKind(t.Context(), as("ops", &latchkeyv1.RestoreKindRequest{Kind: "filament.run"})); err != nil {
		t.Fatal(err)
	}
	if got := names(listKinds(t, a, &latchkeyv1.ListKindsRequest{}).GetKinds()); !slices.Equal(got, []string{"filament.pipeline", "filament.run"}) {
		t.Errorf("kinds after restore = %v", got)
	}
}

func TestListDomains(t *testing.T) {
	a := start(t)
	kinds := filamentKinds()
	kinds[0].DisplayName = "Pipeline"
	register(t, a, "filament", &latchkeyv1.RegisterDomainRequest{
		Domain: "filament", Version: "1.0.0", Kinds: kinds,
		DisplayName: "Filament", LogoUrl: "https://example.com/filament.svg",
	})
	register(t, a, "alchemy", &latchkeyv1.RegisterDomainRequest{Domain: "alchemy", Version: "1.0.0", Kinds: []*latchkeyv1.Kind{
		{Name: "alchemy.model", Actions: []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ}},
	}})

	resp, err := a.domains.ListDomains(t.Context(), as("alice", &latchkeyv1.ListDomainsRequest{}))
	if err != nil {
		t.Fatalf("ListDomains: %v", err)
	}
	got := resp.Msg.GetDomains()
	if len(got) != 2 || got[0].GetName() != "alchemy" || got[0].GetDisplayName() != "" || got[1].GetName() != "filament" {
		t.Fatalf("domains = %v, want alchemy with no display name, then filament", got)
	}
	if got[1].GetDisplayName() != "Filament" || got[1].GetLogoUrl() != "https://example.com/filament.svg" {
		t.Errorf("filament = %v", got[1])
	}
	if list := listKinds(t, a, &latchkeyv1.ListKindsRequest{Domain: "filament"}); list.GetKinds()[0].GetDisplayName() != "Pipeline" {
		t.Errorf("pipeline = %v, want display name Pipeline", list.GetKinds()[0])
	}

	// A logo the UI could not show safely is refused.
	_, err = a.domains.RegisterDomain(t.Context(), as("filament", &latchkeyv1.RegisterDomainRequest{
		Domain: "filament", Version: "1.1.0", LogoUrl: "javascript:alert(1)",
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a script logo = %v, want InvalidArgument", err)
	}
}

func TestListKindsFiltersAndPages(t *testing.T) {
	a := start(t)
	register(t, a, "filament", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: filamentKinds()})
	read := []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ}
	register(t, a, "alchemy", &latchkeyv1.RegisterDomainRequest{Domain: "alchemy", Version: "1.0.0", Kinds: []*latchkeyv1.Kind{
		{Name: "alchemy.model", Actions: read},
		{Name: "alchemy.notebook", Actions: read},
		{Name: "alchemy.workspace", Actions: read},
	}})
	everything := []string{"alchemy.model", "alchemy.notebook", "alchemy.workspace", "filament.pipeline", "filament.run"}

	// No pagination means the full result.
	full := listKinds(t, a, &latchkeyv1.ListKindsRequest{})
	if got := names(full.GetKinds()); !slices.Equal(got, everything) || full.GetPagination().GetTotal() != 5 {
		t.Fatalf("all kinds = %v, total %d", got, full.GetPagination().GetTotal())
	}
	if got := names(listKinds(t, a, &latchkeyv1.ListKindsRequest{Domain: "filament"}).GetKinds()); !slices.Equal(got, everything[3:]) {
		t.Errorf("filament kinds = %v", got)
	}

	// Page 2 points back to page 1 with a cursor a client can see.
	second := listKinds(t, a, &latchkeyv1.ListKindsRequest{Pagination: &latchkeyv1.PaginationRequest{PageSize: 2, Cursor: proto.String(encodeOffset(2))}})
	if prev := second.GetPagination().GetPreviousCursor(); prev == "" {
		t.Error("page 2 has an empty previous cursor")
	} else if got := names(listKinds(t, a, &latchkeyv1.ListKindsRequest{
		Pagination: &latchkeyv1.PaginationRequest{PageSize: 2, Cursor: &prev},
	}).GetKinds()); !slices.Equal(got, everything[:2]) {
		t.Errorf("back from page 2 = %v, want %v", got, everything[:2])
	}

	// A page past the end is empty, and still counts everything.
	past := listKinds(t, a, &latchkeyv1.ListKindsRequest{Pagination: &latchkeyv1.PaginationRequest{PageSize: 2, Cursor: proto.String(encodeOffset(99))}})
	if len(past.GetKinds()) != 0 || past.GetPagination().GetTotal() != 5 || past.GetPagination().NextCursor != nil {
		t.Errorf("past the end = %v", past)
	}

	// Walk forward two at a time, then step back once.
	var walked []string
	page := listKinds(t, a, &latchkeyv1.ListKindsRequest{Pagination: &latchkeyv1.PaginationRequest{PageSize: 2}})
	if page.GetPagination().PreviousCursor != nil {
		t.Errorf("the first page has a previous cursor")
	}
	for {
		if page.GetPagination().GetTotal() != 5 {
			t.Errorf("total = %d, want 5", page.GetPagination().GetTotal())
		}
		walked = append(walked, names(page.GetKinds())...)
		if page.GetPagination().NextCursor == nil {
			break
		}
		page = listKinds(t, a, &latchkeyv1.ListKindsRequest{
			Pagination: &latchkeyv1.PaginationRequest{PageSize: 2, Cursor: page.GetPagination().NextCursor},
		})
	}
	if !slices.Equal(walked, everything) {
		t.Errorf("walked = %v, want %v", walked, everything)
	}
	back := listKinds(t, a, &latchkeyv1.ListKindsRequest{
		Pagination: &latchkeyv1.PaginationRequest{PageSize: 2, Cursor: page.GetPagination().PreviousCursor},
	})
	if got := names(back.GetKinds()); !slices.Equal(got, everything[2:4]) {
		t.Errorf("previous page = %v, want %v", got, everything[2:4])
	}

	bad := "not a cursor"
	_, err := a.domains.ListKinds(t.Context(), as("alice", &latchkeyv1.ListKindsRequest{
		Pagination: &latchkeyv1.PaginationRequest{Cursor: &bad},
	}))
	if codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("bad cursor: code = %v, want invalid_argument", codeOf(err))
	}
}

func TestEnsureTenant(t *testing.T) {
	a := start(t)
	req := &latchkeyv1.EnsureTenantRequest{
		Tenant:     "org_01HACME",
		FirstAdmin: &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "derek"},
	}
	first, err := a.tenants.EnsureTenant(t.Context(), as("filament", req))
	if err != nil {
		t.Fatal(err)
	}
	if !first.Msg.GetCreated() || first.Msg.GetRevision() == 0 {
		t.Fatalf("first call = %v, want created with a revision", first.Msg)
	}

	// The first Admin is bound to admin at tenant scope.
	tenant, err := a.store.LoadTenant(t.Context(), "org_01HACME")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(tenant.Bindings, func(b engine.Binding) bool {
		return b.RoleID == engine.AdminRoleID && b.MemberType == engine.MemberUser && b.MemberID == "derek" && b.TenantScoped()
	}) {
		t.Errorf("bindings = %v, want derek bound to admin", tenant.Bindings)
	}

	// A tenant that exists is left alone, whoever asks and with whatever Admin.
	req.FirstAdmin.Id = "someone-else"
	again, err := a.tenants.EnsureTenant(t.Context(), as("ops", req))
	if err != nil {
		t.Fatal(err)
	}
	if again.Msg.GetCreated() || again.Msg.GetRevision() != first.Msg.GetRevision() {
		t.Errorf("second call = %v, want not created at revision %d", again.Msg, first.Msg.GetRevision())
	}
}

func TestInvalidRequests(t *testing.T) {
	a := start(t)
	register(t, a, "filament", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: filamentKinds()})
	read := []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ}

	registerKind := func(version string, k *latchkeyv1.Kind) error {
		_, err := a.domains.RegisterDomain(t.Context(), as("filament", &latchkeyv1.RegisterDomainRequest{
			Domain: "filament", Version: version, Kinds: []*latchkeyv1.Kind{k},
		}))
		return err
	}
	ensureTenant := func(tenant string, admin *latchkeyv1.Subject) error {
		_, err := a.tenants.EnsureTenant(t.Context(), as("ops", &latchkeyv1.EnsureTenantRequest{Tenant: tenant, FirstAdmin: admin}))
		return err
	}
	retire := func(kind string) error {
		_, err := a.domains.RetireKind(t.Context(), as("ops", &latchkeyv1.RetireKindRequest{Kind: kind}))
		return err
	}

	for _, tc := range []struct {
		name string
		err  error
		want connect.Code
	}{
		{"kind outside the domain", registerKind("1.0.0", &latchkeyv1.Kind{Name: "alchemy.model", Actions: read}), connect.CodeInvalidArgument},
		{"kind with no actions", registerKind("1.0.0", &latchkeyv1.Kind{Name: "filament.sink"}), connect.CodeInvalidArgument},
		{"unspecified action", registerKind("1.0.0", &latchkeyv1.Kind{Name: "filament.sink", Actions: []latchkeyv1.Action{0}}), connect.CodeInvalidArgument},
		{"action outside the vocabulary", registerKind("1.0.0", &latchkeyv1.Kind{Name: "filament.sink", Actions: []latchkeyv1.Action{99}}), connect.CodeInvalidArgument},
		{"version that is not semver", registerKind("latest", &latchkeyv1.Kind{Name: "filament.sink", Actions: read}), connect.CodeInvalidArgument},
		{"retire an unknown kind", retire("filament.nope"), connect.CodeNotFound},
		{"reserved tenant id", ensureTenant("instance", nil), connect.CodeInvalidArgument},
		{"tenant id with a space", ensureTenant("acme corp", nil), connect.CodeInvalidArgument},
		{"first admin with no type", ensureTenant("acme", &latchkeyv1.Subject{Id: "derek"}), connect.CodeInvalidArgument},
		{"first admin with no id", ensureTenant("acme", &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER}), connect.CodeInvalidArgument},
	} {
		if got := codeOf(tc.err); got != tc.want {
			t.Errorf("%s: code = %v (%v), want %v", tc.name, got, tc.err, tc.want)
		}
	}
}

// An oversized request is refused, even from a known caller.
func TestRequestSizeCap(t *testing.T) {
	a := start(t)
	huge := &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: []*latchkeyv1.Kind{
		{Name: strings.Repeat("x", 5<<20)},
	}}
	_, err := a.domains.RegisterDomain(t.Context(), as("filament", huge))
	if codeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("code = %v, want resource_exhausted", codeOf(err))
	}
}

// A caller with no valid token is refused before its message is read: a
// body that cannot be decoded gets unauthenticated, not invalid_argument.
func TestAuthenticatesBeforeReading(t *testing.T) {
	a := start(t)
	for token, want := range map[string]int{"": http.StatusUnauthorized, "filament": http.StatusBadRequest} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
			a.url+latchkeyv1connect.DomainServiceRegisterDomainProcedure, strings.NewReader("not json"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("token %q: status = %d, want %d", token, resp.StatusCode, want)
		}
	}
}

func TestNewRefusesBadConfig(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := server.New(t.Context(), store, nil, authority); err == nil {
		t.Error("New with no authenticator: want an error")
	}
	for name, bad := range map[string]server.Authority{
		// latchkey is reserved, so nobody can own it.
		"owner of latchkey": {Owners: map[string]engine.Subject{"latchkey": filament}},
		"user owner":        {Owners: map[string]engine.Subject{"filament": alice}},
		"user operator":     {Operators: []engine.Subject{alice}},
		"user directory":    {DirectoryOwner: &alice},
	} {
		if _, err := server.New(t.Context(), store, known, bad); err == nil {
			t.Errorf("New with %s: want an error", name)
		}
	}
}
