package main

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/galaxy-io/modules/identity/proxy"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity/oidc"
	"github.com/galaxy-io/latchkey/ui"
)

// setEnv clears every variable Load reads, then sets the given ones, so a
// test sees only what it names.
func setEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, v := range []string{
		"LATCHKEY_SERVER_ADDR", "LATCHKEY_DATASTORE", "LATCHKEY_POSTGRES_DSN", "LATCHKEY_SQLITE_PATH",
		"LATCHKEY_OIDC_ISSUER", "LATCHKEY_OIDC_AUDIENCE", "LATCHKEY_OIDC_SUBJECT_CLAIM", "LATCHKEY_OIDC_TENANT_CLAIM",
		"LATCHKEY_OIDC_SERVICE_RULE", "LATCHKEY_SERVICE_ISSUER", "LATCHKEY_DOMAINS", "LATCHKEY_OPERATORS",
		"LATCHKEY_BOOTSTRAP_TENANT", "LATCHKEY_BOOTSTRAP_ADMIN", "LATCHKEY_MAX_STALENESS", "LATCHKEY_DIRECTORY_OWNER",
		"GALAXY_ALCHEMY_URL", "GALAXY_FILAMENT_URL", "GALAXY_LATCHKEY_URL", "LATCHKEY_UI_OIDC_CLIENT_ID",
		"LATCHKEY_PROXY_ISSUER", "LATCHKEY_PROXY_JWKS_URL", "LATCHKEY_BOOTSTRAP_GROUPS",
	} {
		t.Setenv(v, env[v])
	}
}

func TestLoad(t *testing.T) {
	setEnv(t, map[string]string{
		"LATCHKEY_SERVER_ADDR":        "127.0.0.1:9000",
		"LATCHKEY_DATASTORE":          "sqlite",
		"LATCHKEY_SQLITE_PATH":        "/var/lib/latchkey.db",
		"LATCHKEY_OIDC_ISSUER":        "https://idp.example.com",
		"LATCHKEY_OIDC_AUDIENCE":      "latchkey",
		"LATCHKEY_OIDC_SUBJECT_CLAIM": "oid",
		"LATCHKEY_OIDC_TENANT_CLAIM":  "org_id",
		"LATCHKEY_OIDC_SERVICE_RULE":  "idtyp=app",
		"LATCHKEY_SERVICE_ISSUER":     "https://cluster.example.com",
		"LATCHKEY_DOMAINS":            "filament=service:system:serviceaccount:t-123:filament, alchemy=service:alchemy",
		"LATCHKEY_OPERATORS":          "service:ops, service:management",
		"LATCHKEY_BOOTSTRAP_TENANT":   "org_01HACME",
		"LATCHKEY_BOOTSTRAP_ADMIN":    "user:derek",
		"LATCHKEY_BOOTSTRAP_GROUPS":   "admins=admin, members = creator",
		"LATCHKEY_MAX_STALENESS":      "90s",
		"LATCHKEY_DIRECTORY_OWNER":    "service:management",
		"GALAXY_FILAMENT_URL":         "https://filament.example.com/",
		"LATCHKEY_UI_OIDC_CLIENT_ID":  "latchkey-ui",
	})
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:9000" {
		t.Errorf("Addr = %q", cfg.Addr)
	}
	if cfg.Datastore != (sqliteStore{path: "/var/lib/latchkey.db"}) {
		t.Errorf("Datastore = %#v", cfg.Datastore)
	}
	wantIdentity := oidc.Options{
		Issuer: "https://idp.example.com", Audience: "latchkey", SubjectClaim: "oid", TenantClaim: "org_id",
		ServiceRule: "idtyp=app", ServiceIssuer: "https://cluster.example.com",
	}
	if cfg.Identity != wantIdentity {
		t.Errorf("Identity = %+v", cfg.Identity)
	}
	wantOwners := map[string]engine.Subject{
		"filament": {Type: engine.Service, ID: "system:serviceaccount:t-123:filament"},
		"alchemy":  {Type: engine.Service, ID: "alchemy"},
	}
	if !maps.Equal(cfg.Authority.Owners, wantOwners) {
		t.Errorf("Owners = %v", cfg.Authority.Owners)
	}
	wantOperators := []engine.Subject{{Type: engine.Service, ID: "ops"}, {Type: engine.Service, ID: "management"}}
	if !slices.Equal(cfg.Authority.Operators, wantOperators) {
		t.Errorf("Operators = %v", cfg.Authority.Operators)
	}
	if want := (engine.Subject{Type: engine.Service, ID: "management"}); cfg.Authority.DirectoryOwner != want {
		t.Errorf("DirectoryOwner = %v, want %v", cfg.Authority.DirectoryOwner, want)
	}
	if cfg.MaxStaleness != 90*time.Second {
		t.Errorf("MaxStaleness = %v, want 90s", cfg.MaxStaleness)
	}
	wantBootstrap := Bootstrap{
		Tenant: "org_01HACME",
		Admin:  &engine.Subject{Type: engine.User, ID: "derek"},
		Groups: []datastore.StartingGroup{{ExternalID: "admins", Role: "admin"}, {ExternalID: "members", Role: "creator"}},
	}
	if cfg.Bootstrap == nil || !reflect.DeepEqual(*cfg.Bootstrap, wantBootstrap) {
		t.Errorf("Bootstrap = %+v", cfg.Bootstrap)
	}
	wantOIDC := ui.OIDC{Issuer: "https://idp.example.com", ClientID: "latchkey-ui", TenantClaim: "org_id", SubjectClaim: "oid", Audience: "latchkey"}
	if cfg.UI.OIDC == nil || !reflect.DeepEqual(*cfg.UI.OIDC, wantOIDC) {
		t.Errorf("UI.OIDC = %+v, want %+v", cfg.UI.OIDC, wantOIDC)
	}
	wantProducts := map[string]string{"filament": "https://filament.example.com"}
	if !maps.Equal(cfg.UI.ProductURLs, wantProducts) {
		t.Errorf("UI.ProductURLs = %v", cfg.UI.ProductURLs)
	}
}

// With only a database, as `server -migrate` runs, Load succeeds with the
// defaults: Postgres, port 8080, no owners, operators, directory owner or
// bootstrap.
func TestLoadDefaults(t *testing.T) {
	setEnv(t, map[string]string{"LATCHKEY_POSTGRES_DSN": "postgresql://localhost/latchkey"})
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8080" || cfg.Datastore != (postgresStore{dsn: "postgresql://localhost/latchkey"}) {
		t.Errorf("Load() = %+v", cfg)
	}
	if cfg.MaxStaleness != 5*time.Minute {
		t.Errorf("MaxStaleness = %v, want 5m", cfg.MaxStaleness)
	}
	if len(cfg.Authority.Owners) != 0 || len(cfg.Authority.Operators) != 0 || cfg.Authority.DirectoryOwner != (engine.Subject{}) ||
		cfg.Bootstrap != nil || cfg.Gateway != nil || len(cfg.UI.ProductURLs) != 0 {
		t.Errorf("Load() = %+v, want nobody configured", cfg)
	}
}

// Behind a gateway, people arrive with its assertions and services with their
// own tokens.
func TestLoadGateway(t *testing.T) {
	setEnv(t, map[string]string{
		"LATCHKEY_POSTGRES_DSN":   "postgresql://localhost/latchkey",
		"LATCHKEY_PROXY_ISSUER":   "https://app.example.com",
		"LATCHKEY_PROXY_JWKS_URL": "https://app.example.com/keys",
		"LATCHKEY_SERVICE_ISSUER": "https://cluster.example.com",
		"LATCHKEY_OIDC_AUDIENCE":  "latchkey",
	})
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if want := (proxy.Issuer{URL: "https://app.example.com", Keys: "https://app.example.com/keys"}); cfg.Gateway == nil || *cfg.Gateway != want {
		t.Errorf("Gateway = %+v, want %+v", cfg.Gateway, want)
	}
}

// A group with the admin role stands in for LATCHKEY_BOOTSTRAP_ADMIN.
func TestLoadBootstrapGroupsOnly(t *testing.T) {
	setEnv(t, map[string]string{
		"LATCHKEY_POSTGRES_DSN":     "postgresql://localhost/latchkey",
		"LATCHKEY_BOOTSTRAP_TENANT": "acme",
		"LATCHKEY_BOOTSTRAP_GROUPS": "admins=admin",
		"LATCHKEY_DIRECTORY_OWNER":  "service:management",
	})
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Bootstrap == nil || cfg.Bootstrap.Admin != nil || len(cfg.Bootstrap.Groups) != 1 {
		t.Errorf("Bootstrap = %+v, want one group and no Admin", cfg.Bootstrap)
	}
}

func TestLoadRefuses(t *testing.T) {
	sqlite := map[string]string{"LATCHKEY_DATASTORE": "sqlite", "LATCHKEY_SQLITE_PATH": "latchkey.db"}
	with := func(extra map[string]string) map[string]string {
		env := maps.Clone(sqlite)
		maps.Copy(env, extra)
		return env
	}
	// gateway is a working gateway with one variable changed.
	gateway := func(variable, value string) map[string]string {
		env := with(map[string]string{
			"LATCHKEY_PROXY_ISSUER": "https://app.example.com", "LATCHKEY_PROXY_JWKS_URL": "https://app.example.com/keys",
			"LATCHKEY_SERVICE_ISSUER": "https://cluster.example.com",
		})
		env[variable] = value
		return env
	}
	for name, tc := range map[string]struct {
		env  map[string]string
		want string
	}{
		"no postgres dsn":                    {map[string]string{}, "LATCHKEY_DATASTORE"},
		"no sqlite path":                     {map[string]string{"LATCHKEY_DATASTORE": "sqlite"}, "LATCHKEY_DATASTORE"},
		"unknown backend":                    {map[string]string{"LATCHKEY_DATASTORE": "mysql"}, "LATCHKEY_DATASTORE"},
		"owner missing":                      {with(map[string]string{"LATCHKEY_DOMAINS": "filament"}), "LATCHKEY_DOMAINS"},
		"owner not typed":                    {with(map[string]string{"LATCHKEY_DOMAINS": "filament=filament"}), "LATCHKEY_DOMAINS"},
		"owner with space":                   {with(map[string]string{"LATCHKEY_DOMAINS": "filament= service:filament"}), "LATCHKEY_DOMAINS"},
		"domain twice":                       {with(map[string]string{"LATCHKEY_DOMAINS": "filament=service:a,filament=service:b"}), "LATCHKEY_DOMAINS"},
		"operator a group":                   {with(map[string]string{"LATCHKEY_OPERATORS": "group:ops"}), "LATCHKEY_OPERATORS"},
		"directory owner not typed":          {with(map[string]string{"LATCHKEY_DIRECTORY_OWNER": "management"}), "LATCHKEY_DIRECTORY_OWNER"},
		"directory owner with space":         {with(map[string]string{"LATCHKEY_DIRECTORY_OWNER": " service:management"}), "LATCHKEY_DIRECTORY_OWNER"},
		"directory owner a user":             {with(map[string]string{"LATCHKEY_DIRECTORY_OWNER": "user:management"}), "LATCHKEY_DIRECTORY_OWNER"},
		"bootstrap admin alone":              {with(map[string]string{"LATCHKEY_BOOTSTRAP_ADMIN": "user:derek"}), "LATCHKEY_BOOTSTRAP_TENANT"},
		"bootstrap groups alone":             {with(map[string]string{"LATCHKEY_BOOTSTRAP_GROUPS": "admins=admin"}), "LATCHKEY_BOOTSTRAP_TENANT"},
		"bootstrap tenant alone":             {with(map[string]string{"LATCHKEY_BOOTSTRAP_TENANT": "acme"}), "LATCHKEY_BOOTSTRAP_ADMIN"},
		"bootstrap with no Admin":            {with(map[string]string{"LATCHKEY_BOOTSTRAP_TENANT": "acme", "LATCHKEY_BOOTSTRAP_GROUPS": "members=creator"}), "LATCHKEY_BOOTSTRAP_ADMIN: needed"},
		"bootstrap groups nobody can fill":   {with(map[string]string{"LATCHKEY_BOOTSTRAP_TENANT": "acme", "LATCHKEY_BOOTSTRAP_GROUPS": "admins=admin"}), "LATCHKEY_BOOTSTRAP_GROUPS: needs LATCHKEY_DIRECTORY_OWNER"},
		"bootstrap group with no role":       {with(map[string]string{"LATCHKEY_BOOTSTRAP_TENANT": "acme", "LATCHKEY_BOOTSTRAP_GROUPS": "a=admin,b"}), `LATCHKEY_BOOTSTRAP_GROUPS: "b" is not group=role`},
		"bootstrap role with no group":       {with(map[string]string{"LATCHKEY_BOOTSTRAP_TENANT": "acme", "LATCHKEY_BOOTSTRAP_GROUPS": "a=admin,=viewer"}), `LATCHKEY_BOOTSTRAP_GROUPS: "=viewer" is not group=role`},
		"bootstrap group twice":              {with(map[string]string{"LATCHKEY_BOOTSTRAP_TENANT": "acme", "LATCHKEY_BOOTSTRAP_GROUPS": "a=admin,a=creator"}), "LATCHKEY_BOOTSTRAP_GROUPS: a is listed twice"},
		"gateway issuer alone":               {gateway("LATCHKEY_PROXY_JWKS_URL", ""), "LATCHKEY_PROXY_ISSUER: set together"},
		"gateway keys alone":                 {gateway("LATCHKEY_PROXY_ISSUER", ""), "LATCHKEY_PROXY_ISSUER: set together"},
		"gateway with a users' issuer":       {gateway("LATCHKEY_OIDC_ISSUER", "https://idp.example.com"), "LATCHKEY_PROXY_ISSUER: cannot be set"},
		"gateway without a service issuer":   {gateway("LATCHKEY_SERVICE_ISSUER", ""), "LATCHKEY_PROXY_ISSUER: needs"},
		"gateway that is the service issuer": {gateway("LATCHKEY_SERVICE_ISSUER", "https://app.example.com"), "LATCHKEY_PROXY_ISSUER: must differ"},
		"staleness not a duration":           {with(map[string]string{"LATCHKEY_MAX_STALENESS": "5"}), "LATCHKEY_MAX_STALENESS"},
		"staleness zero":                     {with(map[string]string{"LATCHKEY_MAX_STALENESS": "0s"}), "LATCHKEY_MAX_STALENESS"},
		"ui client without an issuer":        {with(map[string]string{"LATCHKEY_UI_OIDC_CLIENT_ID": "latchkey-ui"}), "LATCHKEY_UI_OIDC_CLIENT_ID"},
		"ui client with only an issuer": {
			with(map[string]string{"LATCHKEY_UI_OIDC_CLIENT_ID": "latchkey-ui", "LATCHKEY_OIDC_ISSUER": "https://idp.example.com", "LATCHKEY_OIDC_AUDIENCE": "latchkey"}),
			"LATCHKEY_UI_OIDC_CLIENT_ID",
		},
		"ui client with only a tenant claim": {
			with(map[string]string{"LATCHKEY_UI_OIDC_CLIENT_ID": "latchkey-ui", "LATCHKEY_OIDC_TENANT_CLAIM": "org_id"}),
			"LATCHKEY_UI_OIDC_CLIENT_ID",
		},
		"product url not a url": {with(map[string]string{"GALAXY_LATCHKEY_URL": "latchkey.example.com"}), "GALAXY_LATCHKEY_URL"},
		"bootstrap admin untyped": {
			with(map[string]string{"LATCHKEY_BOOTSTRAP_TENANT": "acme", "LATCHKEY_BOOTSTRAP_ADMIN": "derek"}),
			"LATCHKEY_BOOTSTRAP_ADMIN",
		},
	} {
		t.Run(name, func(t *testing.T) {
			setEnv(t, tc.env)
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Load() error = %v, want one naming %s", err, tc.want)
			}
		})
	}
}

// Every problem is reported, not just the first, including every bad entry
// in a list.
func TestLoadReportsEverything(t *testing.T) {
	setEnv(t, map[string]string{
		"LATCHKEY_DATASTORE":       "mysql",
		"LATCHKEY_DOMAINS":         "broken,alchemy=alchemy,filament=service:filament",
		"LATCHKEY_OPERATORS":       "ops,group:admins",
		"LATCHKEY_BOOTSTRAP_ADMIN": "user:derek",
	})
	_, err := Load()
	if err == nil {
		t.Fatal("Load() succeeded, want every problem reported")
	}
	for _, want := range []string{
		`LATCHKEY_DATASTORE: unknown backend "mysql"`,
		`LATCHKEY_DOMAINS: "broken" is not domain=type:id`,
		`LATCHKEY_DOMAINS: alchemy:`,
		`LATCHKEY_OPERATORS: subject "ops"`,
		`LATCHKEY_OPERATORS: subject "group:admins"`,
		`LATCHKEY_BOOTSTRAP_TENANT:`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not report %s", err, want)
		}
	}
	if strings.Contains(err.Error(), "filament") {
		t.Errorf("error %q reports the good entry", err)
	}
}

// The UI reads the subject from sub unless the API is told otherwise.
func TestLoadUIOIDCDefaultsTheSubjectClaim(t *testing.T) {
	setEnv(t, map[string]string{"LATCHKEY_UI_OIDC_CLIENT_ID": "latchkey-ui"})
	got, err := loadUIOIDC(oidc.Options{Issuer: "https://idp.example.com", TenantClaim: "org_id"})
	if err != nil || got == nil || got.SubjectClaim != "sub" {
		t.Errorf("loadUIOIDC = %+v, %v, want subject claim sub", got, err)
	}
}
