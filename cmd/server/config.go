package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/galaxy-io/modules/identity/proxy"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/postgres"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity/oidc"
	"github.com/galaxy-io/latchkey/server"
	"github.com/galaxy-io/latchkey/ui"
)

// Config is everything the server reads from the environment. Load reads
// and checks it in one place, and nothing else in the server reads the
// environment. docs/pages/deploy/configuration.mdx lists the
// same variables.
type Config struct {
	Addr      string           // LATCHKEY_SERVER_ADDR, ":8080" by default
	Datastore Datastore        // LATCHKEY_DATASTORE and the backend's own settings
	Identity  oidc.Options     // LATCHKEY_OIDC_*, LATCHKEY_SERVICE_ISSUER
	Gateway   *proxy.Issuer    // LATCHKEY_PROXY_*; nil when neither is set
	Authority server.Authority // LATCHKEY_DOMAINS, LATCHKEY_OPERATORS, LATCHKEY_DIRECTORY_OWNER
	Bootstrap *Bootstrap       // LATCHKEY_BOOTSTRAP_*; nil when neither is set
	// MaxStaleness is how long the policy may go unconfirmed against the
	// database before checks answer Unavailable. LATCHKEY_MAX_STALENESS, a
	// Go duration such as 5m, which is the default.
	MaxStaleness time.Duration
	UI           ui.Config // GALAXY_<PRODUCT>_URL, shared by every Galaxy product
}

// Datastore opens the backend LATCHKEY_DATASTORE chose. Load picks the
// implementation once, so nothing downstream checks the backend name again.
type Datastore interface {
	Open(ctx context.Context) (datastore.Store, error)
}

// postgresStore connects with LATCHKEY_POSTGRES_DSN: as latchkey_owner to
// migrate, and as latchkey_app at runtime.
type postgresStore struct{ dsn string }

func (p postgresStore) Open(ctx context.Context) (datastore.Store, error) {
	return postgres.Open(ctx, p.dsn)
}

// sqliteStore opens the file at LATCHKEY_SQLITE_PATH.
type sqliteStore struct{ path string }

func (s sqliteStore) Open(context.Context) (datastore.Store, error) {
	return sqlite.Open(s.path)
}

// Bootstrap is the tenant to provision at startup. Its first Admin and its
// groups take effect only when the tenant is created.
type Bootstrap struct {
	Tenant string
	Admin  *engine.Subject // nil when a group has the admin role instead
	Groups []datastore.StartingGroup
}

// Load reads the environment and reports every problem at once, each naming
// its variable, so a bad deploy shows the full list on its first failure.
// It only parses: the packages that use a value check what it means.
func Load() (Config, error) {
	var problems []string
	fail := func(variable string, err error) { problems = append(problems, variable+": "+err.Error()) }

	cfg := Config{
		Addr: cmp.Or(os.Getenv("LATCHKEY_SERVER_ADDR"), ":8080"),
		Identity: oidc.Options{
			Issuer:        os.Getenv("LATCHKEY_OIDC_ISSUER"),
			Audience:      os.Getenv("LATCHKEY_OIDC_AUDIENCE"),
			SubjectClaim:  os.Getenv("LATCHKEY_OIDC_SUBJECT_CLAIM"),
			TenantClaim:   os.Getenv("LATCHKEY_OIDC_TENANT_CLAIM"),
			ServiceRule:   os.Getenv("LATCHKEY_OIDC_SERVICE_RULE"),
			ServiceIssuer: os.Getenv("LATCHKEY_SERVICE_ISSUER"),
		},
	}

	var (
		err  error
		errs []error
	)
	if cfg.Datastore, err = loadDatastore(); err != nil {
		fail("LATCHKEY_DATASTORE", err)
	}
	cfg.Authority.Owners, errs = loadOwners(os.Getenv("LATCHKEY_DOMAINS"))
	for _, err := range errs {
		fail("LATCHKEY_DOMAINS", err)
	}
	cfg.Authority.Operators, errs = loadSubjects(os.Getenv("LATCHKEY_OPERATORS"))
	for _, err := range errs {
		fail("LATCHKEY_OPERATORS", err)
	}
	if owner := os.Getenv("LATCHKEY_DIRECTORY_OWNER"); owner != "" {
		cfg.Authority.DirectoryOwner, err = engine.ParseSubject(owner)
		switch {
		case err != nil:
			fail("LATCHKEY_DIRECTORY_OWNER", err)
		case cfg.Authority.DirectoryOwner.Type != engine.Service:
			fail("LATCHKEY_DIRECTORY_OWNER", fmt.Errorf("%s is not a service", owner))
		}
	}
	cfg.Bootstrap = loadBootstrap(fail)
	if cfg.Gateway, err = loadGateway(cfg.Identity); err != nil {
		fail("LATCHKEY_PROXY_ISSUER", err)
	}
	if cfg.MaxStaleness, err = loadDuration(os.Getenv("LATCHKEY_MAX_STALENESS"), 5*time.Minute); err != nil {
		fail("LATCHKEY_MAX_STALENESS", err)
	}
	if cfg.UI.OIDC, err = loadUIOIDC(cfg.Identity); err != nil {
		fail("LATCHKEY_UI_OIDC_CLIENT_ID", err)
	}
	// The error already names its GALAXY_<PRODUCT>_URL variable.
	if cfg.UI.ProductURLs, err = ui.ProductURLsFromEnv(os.Getenv); err != nil {
		problems = append(problems, err.Error())
	}
	if len(problems) > 0 {
		return Config{}, errors.New(strings.Join(problems, "; "))
	}
	return cfg, nil
}

// loadDatastore picks the backend: postgres, the default, or sqlite.
func loadDatastore() (Datastore, error) {
	switch backend := os.Getenv("LATCHKEY_DATASTORE"); backend {
	case "", "postgres":
		dsn := os.Getenv("LATCHKEY_POSTGRES_DSN")
		if dsn == "" {
			return nil, errors.New("postgres needs LATCHKEY_POSTGRES_DSN")
		}
		return postgresStore{dsn: dsn}, nil
	case "sqlite":
		path := os.Getenv("LATCHKEY_SQLITE_PATH")
		if path == "" {
			return nil, errors.New("sqlite needs LATCHKEY_SQLITE_PATH")
		}
		return sqliteStore{path: path}, nil
	default:
		return nil, fmt.Errorf("unknown backend %q (postgres, sqlite)", backend)
	}
}

// loadOwners reads comma-separated domain=type:id pairs. It returns a
// problem for every bad entry, not just the first.
func loadOwners(value string) (map[string]engine.Subject, []error) {
	owners := map[string]engine.Subject{}
	var errs []error
	for _, pair := range list(value) {
		domain, owner, ok := strings.Cut(pair, "=")
		if !ok {
			errs = append(errs, fmt.Errorf("%q is not domain=type:id", pair))
			continue
		}
		subject, err := engine.ParseSubject(owner)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", domain, err))
			continue
		}
		if _, twice := owners[domain]; twice {
			errs = append(errs, fmt.Errorf("%s is listed twice", domain))
			continue
		}
		owners[domain] = subject
	}
	return owners, errs
}

// loadSubjects reads comma-separated type:id subjects. It returns a problem
// for every bad entry, not just the first.
func loadSubjects(value string) ([]engine.Subject, []error) {
	entries := list(value)
	subjects := make([]engine.Subject, 0, len(entries))
	var errs []error
	for _, entry := range entries {
		subject, err := engine.ParseSubject(entry)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		subjects = append(subjects, subject)
	}
	return subjects, errs
}

// loadBootstrap reads LATCHKEY_BOOTSTRAP_TENANT with LATCHKEY_BOOTSTRAP_ADMIN,
// LATCHKEY_BOOTSTRAP_GROUPS or both. One of them must name an Admin: neither
// is applied again once the tenant exists, so a redeploy could not add one.
func loadBootstrap(fail func(variable string, err error)) *Bootstrap {
	b := Bootstrap{Tenant: os.Getenv("LATCHKEY_BOOTSTRAP_TENANT")}
	admin, groups := os.Getenv("LATCHKEY_BOOTSTRAP_ADMIN"), os.Getenv("LATCHKEY_BOOTSTRAP_GROUPS")
	if b.Tenant == "" && admin == "" && groups == "" {
		return nil
	}
	if b.Tenant == "" {
		fail("LATCHKEY_BOOTSTRAP_TENANT", errors.New("needed with LATCHKEY_BOOTSTRAP_ADMIN or LATCHKEY_BOOTSTRAP_GROUPS"))
	}
	var errs []error
	b.Groups, errs = loadGroups(groups)
	for _, err := range errs {
		fail("LATCHKEY_BOOTSTRAP_GROUPS", err)
	}
	if groups != "" && os.Getenv("LATCHKEY_DIRECTORY_OWNER") == "" {
		fail("LATCHKEY_BOOTSTRAP_GROUPS", errors.New("needs LATCHKEY_DIRECTORY_OWNER, the only caller that can add people to them"))
	}
	if admin != "" {
		subject, err := engine.ParseSubject(admin)
		if err != nil {
			fail("LATCHKEY_BOOTSTRAP_ADMIN", err)
		}
		b.Admin = &subject
		return &b
	}
	if !slices.ContainsFunc(b.Groups, func(g datastore.StartingGroup) bool { return g.Role == engine.BuiltinRoles[engine.AdminRoleID].Name }) {
		fail("LATCHKEY_BOOTSTRAP_ADMIN", errors.New("needed unless a group in LATCHKEY_BOOTSTRAP_GROUPS has the admin role"))
	}
	return &b
}

// loadGroups reads comma-separated group=role pairs. It returns a problem
// for every bad entry, not just the first.
func loadGroups(value string) ([]datastore.StartingGroup, []error) {
	var (
		groups []datastore.StartingGroup
		errs   []error
	)
	for _, pair := range list(value) {
		id, role, _ := strings.Cut(pair, "=")
		id, role = strings.TrimSpace(id), strings.TrimSpace(role)
		switch {
		case id == "" || role == "":
			errs = append(errs, fmt.Errorf("%q is not group=role", pair))
		case slices.ContainsFunc(groups, func(g datastore.StartingGroup) bool { return g.ExternalID == id }):
			errs = append(errs, fmt.Errorf("%s is listed twice", id))
		default:
			groups = append(groups, datastore.StartingGroup{ExternalID: id, Role: role})
		}
	}
	return groups, errs
}

// loadGateway reads the gateway whose assertions sign people in, in place of
// the users' identity provider.
func loadGateway(identity oidc.Options) (*proxy.Issuer, error) {
	gateway := proxy.Issuer{URL: os.Getenv("LATCHKEY_PROXY_ISSUER"), Keys: os.Getenv("LATCHKEY_PROXY_JWKS_URL")}
	switch {
	case gateway == proxy.Issuer{}:
		return nil, nil
	case gateway.URL == "" || gateway.Keys == "":
		return nil, errors.New("set together with LATCHKEY_PROXY_JWKS_URL")
	case identity.Issuer != "":
		return nil, errors.New("cannot be set with LATCHKEY_OIDC_ISSUER, since people sign in one way")
	case identity.ServiceIssuer == "":
		return nil, errors.New("needs LATCHKEY_SERVICE_ISSUER, whose tokens products call with")
	case gateway.URL == identity.ServiceIssuer:
		// An assertion sent as a bearer token would pass as a service's, good
		// for every procedure and tied to no tenant.
		return nil, errors.New("must differ from LATCHKEY_SERVICE_ISSUER")
	}
	return &gateway, nil
}

// loadDuration reads a positive Go duration, such as 90s or 5m. Empty
// means fallback.
func loadDuration(value string, fallback time.Duration) (time.Duration, error) {
	if value == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("%s is not positive", value)
	}
	return d, nil
}

// list splits a comma-separated value and drops the space around each entry.
func list(value string) []string {
	var entries []string
	for entry := range strings.SplitSeq(value, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			entries = append(entries, entry)
		}
	}
	return entries
}

// loadUIOIDC reads the admin UI's client id. The UI signs in with the users'
// identity provider and reads its token with the API's claim names, so it
// needs that issuer and its tenant claim. Unset leaves the UI's sign-in off.
func loadUIOIDC(identity oidc.Options) (*ui.OIDC, error) {
	clientID := os.Getenv("LATCHKEY_UI_OIDC_CLIENT_ID")
	if clientID == "" {
		return nil, nil
	}
	if identity.Issuer == "" || identity.TenantClaim == "" {
		return nil, errors.New("needs LATCHKEY_OIDC_ISSUER and LATCHKEY_OIDC_TENANT_CLAIM")
	}
	return &ui.OIDC{
		Issuer:       identity.Issuer,
		ClientID:     clientID,
		TenantClaim:  identity.TenantClaim,
		SubjectClaim: cmp.Or(identity.SubjectClaim, "sub"),
		Audience:     identity.Audience,
	}, nil
}
