package server_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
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
// ops is the operator, and alice is a user with no instance rights. The
// tenant-* callers carry a configured service's id from inside a tenant.
var (
	filament = engine.Subject{Type: engine.Service, ID: "filament"}
	alchemy  = engine.Subject{Type: engine.Service, ID: "alchemy"}
	ops      = engine.Subject{Type: engine.Service, ID: "ops"}
	alice    = engine.Subject{Type: engine.User, ID: "alice"}
	derek    = engine.Subject{Type: engine.User, ID: "derek"}
	bob      = engine.Subject{Type: engine.User, ID: "bob"}
	eve      = engine.Subject{Type: engine.User, ID: "eve"}
	ivan     = engine.Subject{Type: engine.User, ID: "ivan"}
	robot    = engine.Subject{Type: engine.Service, ID: "robot"}
	mgmt     = engine.Subject{Type: engine.Service, ID: "management"}

	known = callers{
		"filament": {Subject: filament},
		"alchemy":  {Subject: alchemy},
		"ops":      {Subject: ops},
		"alice":    {Subject: alice, Tenant: "acme"},
		"derek":    {Subject: derek, Tenant: "acme"},
		"bob":      {Subject: bob, Tenant: "acme"},
		"eve":      {Subject: eve, Tenant: "acme"},
		"ivan":     {Subject: ivan, Tenant: "initech"},
		"robot":    {Subject: robot, Tenant: "acme"},

		"tenant-filament": {Subject: filament, Tenant: "acme"},
		"tenant-ops":      {Subject: ops, Tenant: "acme"},

		// ivan, initech's Admin, with a token from inside acme.
		"ivan-in-acme": {Subject: ivan, Tenant: "acme"},

		// Staff acting as derek, acme's Admin.
		"derek-as-staff": {Subject: derek, Tenant: "acme", Impersonator: "staff:sam"},
		// A user no seed stores, for tests that store her themselves.
		"nora": {Subject: engine.Subject{Type: engine.User, ID: "nora"}, Tenant: "acme"},
		// Staff acting as filament, the owner of the filament domain.
		"filament-as-staff": {Subject: filament, Impersonator: "staff:sam"},
		// Staff acting as ops, the operator.
		"ops-as-staff": {Subject: ops, Impersonator: "staff:sam"},

		// management is the directory owner. The others carry its id from
		// inside a tenant, as a user, or with staff acting as it.
		"management":          {Subject: mgmt},
		"tenant-management":   {Subject: mgmt, Tenant: "acme"},
		"user-management":     {Subject: engine.Subject{Type: engine.User, ID: mgmt.ID}},
		"management-as-staff": {Subject: mgmt, Impersonator: "staff:sam"},
		// A caller the authenticator names no one.
		"nobody": {},
		// A user acme has never stored, for the directory to deactivate.
		"ghost": {Subject: engine.Subject{Type: engine.User, ID: "ghost"}, Tenant: "acme"},
	}
	authority = server.Authority{
		Owners:         map[string]engine.Subject{"filament": filament, "alchemy": alchemy},
		Operators:      []engine.Subject{ops},
		DirectoryOwner: mgmt,
	}
)

type api struct {
	url      string
	domains  latchkeyv1connect.DomainServiceClient
	tenants  latchkeyv1connect.TenantServiceClient
	authz    latchkeyv1connect.AuthorizationServiceClient
	roles    latchkeyv1connect.RoleServiceClient
	bindings latchkeyv1connect.BindingServiceClient
	groups   latchkeyv1connect.GroupServiceClient
	subjects latchkeyv1connect.SubjectServiceClient
	audit    latchkeyv1connect.AuditServiceClient
	dir      latchkeyv1connect.DirectoryServiceClient
	store    *sqlite.Store
	srv      *server.Server
}

// start serves the API over HTTP from a fresh SQLite store, with the
// server's background work running.
func start(t *testing.T, opts ...server.Option) api {
	t.Helper()
	return startWith(t, authority, opts...)
}

// startWith is start with another authority.
func startWith(t *testing.T, authority server.Authority, opts ...server.Option) api {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(t.Context(), store, known, authority, opts...)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		srv.Run(ctx)
	}()
	t.Cleanup(func() { stop(); <-ran })
	mux := http.NewServeMux()
	srv.Mount(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return api{
		url:      ts.URL,
		domains:  latchkeyv1connect.NewDomainServiceClient(ts.Client(), ts.URL),
		tenants:  latchkeyv1connect.NewTenantServiceClient(ts.Client(), ts.URL),
		authz:    latchkeyv1connect.NewAuthorizationServiceClient(ts.Client(), ts.URL),
		roles:    latchkeyv1connect.NewRoleServiceClient(ts.Client(), ts.URL),
		bindings: latchkeyv1connect.NewBindingServiceClient(ts.Client(), ts.URL),
		groups:   latchkeyv1connect.NewGroupServiceClient(ts.Client(), ts.URL),
		subjects: latchkeyv1connect.NewSubjectServiceClient(ts.Client(), ts.URL),
		audit:    latchkeyv1connect.NewAuditServiceClient(ts.Client(), ts.URL),
		dir:      latchkeyv1connect.NewDirectoryServiceClient(ts.Client(), ts.URL),
		store:    store,
		srv:      srv,
	}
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
	listDomains := func(token string) error {
		_, err := a.domains.ListDomains(t.Context(), as(token, &latchkeyv1.ListDomainsRequest{}))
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
		{"no token lists domains", listDomains, "", connect.CodeUnauthenticated},
		{"anyone lists domains", listDomains, "alice", 0},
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

// A validate_only push is checked as a real one is, then kept nowhere: not
// the kinds, the instance revision or the instance's audit log. It reports
// the changes the same real push then makes.
func TestRegisterDomainValidateOnly(t *testing.T) {
	a := start(t)
	first := register(t, a, "filament", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: filamentKinds()})
	if got := changeNames(first); !slices.Equal(got, []string{"+filament.pipeline", "+filament.run"}) {
		t.Fatalf("the first push changed %v, want both kinds new, parent first", got)
	}
	auditBefore, err := a.audit.ListAuditEntries(t.Context(), as("ops", &latchkeyv1.ListAuditEntriesRequest{}))
	if err != nil {
		t.Fatal(err)
	}

	// The next build adds a kind, retires an action and names the domain.
	next := &latchkeyv1.RegisterDomainRequest{
		Domain: "filament", Version: "1.1.0", DisplayName: "Filament",
		Kinds:          append(filamentKinds(), &latchkeyv1.Kind{Name: "filament.connection", Actions: []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ}}),
		RetiredActions: map[string]*latchkeyv1.ActionList{"filament.pipeline": {Actions: []latchkeyv1.Action{latchkeyv1.Action_ACTION_INVOKE}}},
	}
	next.Kinds[0].Actions = next.Kinds[0].Actions[:4] // all but invoke
	check := proto.CloneOf(next)
	check.ValidateOnly = true
	dry := register(t, a, "filament", check)
	if !dry.GetChanged() || dry.GetNewestVersion() != "v1.1.0" || dry.GetInstanceRevision() != 0 {
		t.Fatalf("dry run = %v, want changed at v1.1.0 with no revision", dry)
	}
	want := []string{"+filament.connection", "~filament.pipeline", "~filament"}
	if got := changeNames(dry); !slices.Equal(got, want) {
		t.Fatalf("dry run changes = %v, want %v", got, want)
	}
	pipeline := dry.GetChanges()[1]
	if before, after := pipeline.GetBefore().AsMap()["actions"].([]any), pipeline.GetAfter().AsMap()["actions"].([]any); len(before) != 5 || len(after) != 4 || slices.Contains(after, any("invoke")) {
		t.Fatalf("pipeline's actions went from %v to %v, want invoke retired", before, after)
	}
	if op := pipeline.GetOperation(); op != "kind.upsert" {
		t.Fatalf("pipeline's change is a %q, want kind.upsert", op)
	}
	list := listKinds(t, a, &latchkeyv1.ListKindsRequest{})
	if got := names(list.GetKinds()); slices.Contains(got, "filament.connection") || list.GetInstanceRevision() != first.GetInstanceRevision() {
		t.Fatalf("after a dry run kinds = %v at %d, want them unchanged at %d", got, list.GetInstanceRevision(), first.GetInstanceRevision())
	}
	auditAfter, err := a.audit.ListAuditEntries(t.Context(), as("ops", &latchkeyv1.ListAuditEntriesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if len(auditAfter.Msg.GetEntries()) != len(auditBefore.Msg.GetEntries()) {
		t.Fatalf("a dry run left %d audit entries", len(auditAfter.Msg.GetEntries())-len(auditBefore.Msg.GetEntries()))
	}
	// Nor its version: a real push between the two still counts as newer.
	if real := register(t, a, "filament", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.5"}); real.GetNewestVersion() != "v1.0.5" {
		t.Fatalf("a push of 1.0.5 after a dry run of 1.1.0 = %v, want it the newest", real)
	}
	// The real push makes the changes the dry run listed, and no more after.
	real := register(t, a, "filament", next)
	if got := changeNames(real); !slices.Equal(got, want) || real.GetInstanceRevision() == 0 {
		t.Fatalf("the real push changed %v at %d, want %v", got, real.GetInstanceRevision(), want)
	}
	if again := register(t, a, "filament", check); again.GetChanged() || len(again.GetChanges()) != 0 {
		t.Fatalf("a dry run of the same push = %v, want no changes", again)
	}

	// What a real push is refused for, a dry run is refused for too.
	_, err = a.domains.RegisterDomain(t.Context(), as("filament", &latchkeyv1.RegisterDomainRequest{
		Domain: "filament", Version: "1.2.0", ValidateOnly: true,
		Kinds: []*latchkeyv1.Kind{{Name: "alchemy.flow", Actions: []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ}}},
	}))
	if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "alchemy.flow") {
		t.Fatalf("a dry run of another domain's kind: %v, want InvalidArgument naming it", err)
	}
	// And only the owner may make one, as itself.
	for _, token := range []string{"alchemy", "filament-as-staff"} {
		_, err = a.domains.RegisterDomain(t.Context(), as(token, &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.2.0", ValidateOnly: true}))
		if codeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("a dry run by %s: %v, want PermissionDenied", token, err)
		}
	}
}

// changeNames lists a push's changes as +name for a new entry and ~name for
// a changed one.
func changeNames(resp *latchkeyv1.RegisterDomainResponse) []string {
	var out []string
	for _, c := range resp.GetChanges() {
		sign := "~"
		if c.GetBefore() == nil {
			sign = "+"
		}
		name, _ := c.GetAfter().AsMap()["name"].(string)
		out = append(out, sign+name)
	}
	return out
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
	if rev, want := resp.Msg.GetInstanceRevision(), listKinds(t, a, &latchkeyv1.ListKindsRequest{}).GetInstanceRevision(); rev != want || rev == 0 {
		t.Errorf("instance revision = %d, want %d", rev, want)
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
	if !first.Msg.GetCreated() || first.Msg.GetRevision() == 0 || !first.Msg.GetAdminBound() {
		t.Fatalf("first call = %v, want created with a revision and its Admin bound", first.Msg)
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
	if again.Msg.GetCreated() || again.Msg.GetAdminBound() || again.Msg.GetRevision() != first.Msg.GetRevision() {
		t.Errorf("second call = %v, want not created at revision %d", again.Msg, first.Msg.GetRevision())
	}

	// Sentence 8: a created tenant reports admin_bound exactly when
	// first_admin was sent.
	bare, err := a.tenants.EnsureTenant(t.Context(), as("filament", &latchkeyv1.EnsureTenantRequest{Tenant: "org_01HBARE"}))
	if err != nil || !bare.Msg.GetCreated() || bare.Msg.GetAdminBound() {
		t.Errorf("creating with no first Admin = %v, %v, want created with nothing bound", bare.Msg, err)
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
		"owner of latchkey":    {Owners: map[string]engine.Subject{"latchkey": filament}},
		"user owner":           {Owners: map[string]engine.Subject{"filament": alice}},
		"user operator":        {Operators: []engine.Subject{alice}},
		"user directory owner": {DirectoryOwner: alice},
	} {
		if _, err := server.New(t.Context(), store, known, bad); err == nil {
			t.Errorf("New with %s: want an error", name)
		}
	}
}

// A database role names an owned domain, or startup refuses it.
func TestNewRefusesARoleWithNoOwner(t *testing.T) {
	store, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, err = server.New(t.Context(), store, known, server.Authority{
		Owners:  map[string]engine.Subject{"filament": filament},
		DBRoles: map[string]string{"alchemy": "alchemy_app"},
	})
	if err == nil {
		t.Error("New accepted a role for alchemy, which has no owner")
	}
}
