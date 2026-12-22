package gateway

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/galaxy-io/modules/identity/proxy"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity/oidc"
	"github.com/galaxy-io/latchkey/server"
)

const (
	audience = "latchkey"
	opsID    = "ops" // a service, the operator and filament's owner
)

// issuer signs tokens with an Ed25519 key it publishes, as Edge does.
type issuer struct {
	url    string
	signer jose.Signer
}

func newIssuer(t *testing.T) issuer {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: jose.JSONWebKey{Key: private, KeyID: "k1"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": srv.URL, "jwks_uri": srv.URL + "/keys", "id_token_signing_alg_values_supported": []string{"EdDSA"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: public, KeyID: "k1", Algorithm: "EdDSA", Use: "sig"}}})
	})
	return issuer{url: srv.URL, signer: signer}
}

// sign mints a token valid for a minute. claims add to its defaults or
// replace them, and a nil one is left out.
func (i issuer) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	now := time.Now()
	all := map[string]any{"iss": i.url, "aud": audience, "iat": now.Unix(), "exp": now.Add(time.Minute).Unix()}
	maps.Copy(all, claims)
	maps.DeleteFunc(all, func(_ string, v any) bool { return v == nil })
	raw, err := jwt.Signed(i.signer).Claims(all).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestAuthenticate calls a real server, in which derek and the service robot
// are acme's Admins, gone is deactivated there and globex is another tenant.
func TestAuthenticate(t *testing.T) {
	edge, cluster, stranger := newIssuer(t), newIssuer(t), newIssuer(t)
	url := serve(t, edge, cluster)
	roles := latchkeyv1connect.NewRoleServiceClient(http.DefaultClient, url)
	authz := latchkeyv1connect.NewAuthorizationServiceClient(http.DefaultClient, url)
	tenants := latchkeyv1connect.NewTenantServiceClient(http.DefaultClient, url)

	listRoles := func(h http.Header) error {
		req := connect.NewRequest(&latchkeyv1.ListRolesRequest{Tenant: "acme"})
		maps.Copy(req.Header(), h)
		_, err := roles.ListRoles(t.Context(), req)
		return err
	}
	checkSelf := func(user string) func(http.Header) error {
		return func(h http.Header) error {
			req := connect.NewRequest(&latchkeyv1.CheckRequest{
				Tenant: "acme", Subject: &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: user},
				Kind: "filament.pipeline", Action: latchkeyv1.Action_ACTION_READ,
			})
			maps.Copy(req.Header(), h)
			_, err := authz.Check(t.Context(), req)
			return err
		}
	}
	ensureTenant := func(h http.Header) error {
		req := connect.NewRequest(&latchkeyv1.EnsureTenantRequest{Tenant: "initech"})
		maps.Copy(req.Header(), h)
		_, err := tenants.EnsureTenant(t.Context(), req)
		return err
	}

	// assertion is derek's in acme for ListRoles, changed by claims.
	assertion := func(claims map[string]any) http.Header {
		all := map[string]any{"sub": "derek", "tenant": "acme", "rpc": latchkeyv1connect.RoleServiceListRolesProcedure}
		maps.Copy(all, claims)
		return http.Header{proxy.AssertionHeader: {edge.sign(t, all)}}
	}
	check := latchkeyv1connect.AuthorizationServiceCheckProcedure
	ensure := latchkeyv1connect.TenantServiceEnsureTenantProcedure
	operator := http.Header{"Authorization": {"Bearer " + cluster.sign(t, map[string]any{"sub": opsID})}}
	both := func(h http.Header) http.Header {
		h = h.Clone()
		maps.Copy(h, operator)
		return h
	}

	register := connect.NewRequest(&latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: []*latchkeyv1.Kind{
		{Name: "filament.pipeline", Actions: []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ}},
	}})
	maps.Copy(register.Header(), operator)
	if _, err := latchkeyv1connect.NewDomainServiceClient(http.DefaultClient, url).RegisterDomain(t.Context(), register); err != nil {
		t.Fatalf("a product's own token: %v", err)
	}

	for name, tc := range map[string]struct {
		call   func(http.Header) error
		header http.Header
		want   connect.Code // 0 for allowed
	}{
		"an Admin manages their tenant":              {listRoles, assertion(nil), 0},
		"anyone else does not":                       {listRoles, assertion(map[string]any{"sub": "alice"}), connect.CodePermissionDenied},
		"an Admin of another tenant does not":        {listRoles, assertion(map[string]any{"tenant": "globex"}), connect.CodePermissionDenied},
		"a service the gateway vouches for does too": {listRoles, assertion(map[string]any{"sub": nil, "service": "robot"}), 0},
		"a person not seen before asks about self":   {checkSelf("nora"), assertion(map[string]any{"sub": "nora", "rpc": check}), 0},
		"a deactivated person does not":              {checkSelf("gone"), assertion(map[string]any{"sub": "gone", "rpc": check}), connect.CodePermissionDenied},
		"a service's own token still works":          {ensureTenant, operator, 0},
		"an asserted service holds no instance role": {ensureTenant, assertion(map[string]any{"sub": nil, "service": opsID, "rpc": ensure}), connect.CodePermissionDenied},

		"nothing to go by":                       {listRoles, http.Header{}, connect.CodeUnauthenticated},
		"an assertion for another procedure":     {listRoles, assertion(map[string]any{"rpc": check}), connect.CodeUnauthenticated},
		"an assertion for no procedure":          {listRoles, assertion(map[string]any{"rpc": nil}), connect.CodeUnauthenticated},
		"an assertion with no tenant":            {listRoles, assertion(map[string]any{"tenant": nil}), connect.CodeUnauthenticated},
		"an assertion with no caller":            {listRoles, assertion(map[string]any{"sub": nil}), connect.CodeUnauthenticated},
		"an assertion for another product":       {listRoles, assertion(map[string]any{"aud": "filament"}), connect.CodeUnauthenticated},
		"an expired assertion":                   {listRoles, assertion(map[string]any{"exp": time.Now().Add(-time.Minute).Unix()}), connect.CodeUnauthenticated},
		"an assertion good for an hour":          {listRoles, assertion(map[string]any{"exp": time.Now().Add(time.Hour).Unix()}), connect.CodeUnauthenticated},
		"an assertion from another issuer":       {listRoles, http.Header{proxy.AssertionHeader: {stranger.sign(t, map[string]any{"sub": "derek", "tenant": "acme", "rpc": latchkeyv1connect.RoleServiceListRolesProcedure})}}, connect.CodeUnauthenticated},
		"another issuer posing as the gateway":   {listRoles, http.Header{proxy.AssertionHeader: {stranger.sign(t, map[string]any{"iss": edge.url, "sub": "derek", "tenant": "acme", "rpc": latchkeyv1connect.RoleServiceListRolesProcedure})}}, connect.CodeUnauthenticated},
		"an assertion as a bearer token":         {listRoles, http.Header{"Authorization": {"Bearer " + assertion(nil).Get(proxy.AssertionHeader)}}, connect.CodeUnauthenticated},
		"an empty assertion beside a good token": {ensureTenant, both(http.Header{proxy.AssertionHeader: {""}}), connect.CodeUnauthenticated},
		"a bad assertion beside a good token":    {ensureTenant, both(assertion(nil)), connect.CodeUnauthenticated},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.call(tc.header)
			if tc.want == 0 && err != nil || tc.want != 0 && connect.CodeOf(err) != tc.want {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

// serve runs a server that trusts edge's assertions and cluster's tokens.
func serve(t *testing.T, edge, cluster issuer) string {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	admin := engine.Subject{Type: engine.User, ID: "derek"}
	for _, tenant := range []string{"acme", "globex"} {
		if _, _, err := store.EnsureTenant(ctx, tenant, &admin, datastore.Actor{ID: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	gone, robot := engine.Subject{Type: engine.User, ID: "gone"}, engine.Subject{Type: engine.Service, ID: "robot"}
	if _, err := store.WriteTenant(ctx, "acme", datastore.Actor{ID: "test"}, func(tx datastore.TenantTx) error {
		if _, err := tx.AddSubject(ctx, datastore.SubjectSpec{Subject: gone}); err != nil {
			return err
		}
		if _, err := tx.SetSubjectActive(ctx, gone, false); err != nil {
			return err
		}
		if _, err := tx.AddSubject(ctx, datastore.SubjectSpec{Subject: robot}); err != nil {
			return err
		}
		_, err := tx.CreateBinding(ctx, datastore.BindingSpec{Role: "admin", MemberType: engine.MemberService, MemberID: robot.ID})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	tokens, err := oidc.New(ctx, oidc.Options{ServiceIssuer: cluster.url, Audience: audience})
	if err != nil {
		t.Fatal(err)
	}
	auth, err := New(ctx, proxy.Issuer{URL: edge.url, Keys: edge.url + "/keys"}, audience, tokens)
	if err != nil {
		t.Fatal(err)
	}
	ops := engine.Subject{Type: engine.Service, ID: opsID}
	api, err := server.New(ctx, store, auth, server.Authority{Owners: map[string]engine.Subject{"filament": ops}, Operators: []engine.Subject{ops}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		api.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	mux := http.NewServeMux()
	api.Mount(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}
