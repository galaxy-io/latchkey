package oidc

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
)

const audience = "latchkey"

// testIssuer is an OIDC issuer in this process: it serves a discovery
// document and its public key, and mints tokens signed with the private one.
type testIssuer struct {
	url        string
	signer     jose.Signer
	keyFetches atomic.Int32 // requests for the public key
}

func newIssuer(t *testing.T) *testIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "test"}},
		(&jose.SignerOptions{}).WithType("JWT"),
	)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	iss := &testIssuer{url: srv.URL, signer: signer}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                srv.URL,
			"jwks_uri":                              srv.URL + "/keys",
			"authorization_endpoint":                srv.URL + "/authorize",
			"token_endpoint":                        srv.URL + "/token",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		iss.keyFetches.Add(1)
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "test", Algorithm: "RS256", Use: "sig"},
		}})
	})
	return iss
}

// token mints a token from this issuer for the test audience, valid for an
// hour. claims add to those defaults or replace them.
func (i *testIssuer) token(t *testing.T, claims map[string]any) string {
	t.Helper()
	now := time.Now()
	all := map[string]any{"iss": i.url, "aud": audience, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}
	maps.Copy(all, claims)
	raw, err := jwt.Signed(i.signer).Claims(all).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func bearer(token string) http.Header {
	return http.Header{"Authorization": {"Bearer " + token}}
}

// authenticator trusts idp for users and cluster for services, the way a
// standalone install with WorkOS and Kubernetes would be configured.
func authenticator(t *testing.T, idp, cluster *testIssuer) *Authenticator {
	t.Helper()
	a, err := New(t.Context(), Options{
		Issuer:        idp.url,
		Audience:      audience,
		TenantClaim:   "org_id",
		ServiceRule:   "idtyp=app",
		ServiceIssuer: cluster.url,
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAuthenticate(t *testing.T) {
	idp, cluster := newIssuer(t), newIssuer(t)
	a := authenticator(t, idp, cluster)

	cases := map[string]struct {
		token string
		want  identity.Caller
	}{
		"a user": {
			idp.token(t, map[string]any{"sub": "user_01H", "org_id": "org_01H"}),
			identity.Caller{Subject: engine.Subject{Type: engine.User, ID: "user_01H"}, Tenant: "org_01H"},
		},
		"an app token from the identity provider": {
			idp.token(t, map[string]any{"sub": "app_01H", "idtyp": "app", "org_id": "org_01H"}),
			identity.Caller{Subject: engine.Subject{Type: engine.Service, ID: "app_01H"}, Tenant: "org_01H"},
		},
		"an app token with no tenant": {
			idp.token(t, map[string]any{"sub": "app_01H", "idtyp": "app"}),
			identity.Caller{Subject: engine.Subject{Type: engine.Service, ID: "app_01H"}},
		},
		"a product's service account": {
			cluster.token(t, map[string]any{"sub": "system:serviceaccount:t-123:filament"}),
			identity.Caller{Subject: engine.Subject{Type: engine.Service, ID: "system:serviceaccount:t-123:filament"}},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := a.Authenticate(t.Context(), bearer(c.token))
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("caller = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestAuthenticateRefuses(t *testing.T) {
	idp, cluster, stranger := newIssuer(t), newIssuer(t), newIssuer(t)
	a := authenticator(t, idp, cluster)
	user := map[string]any{"sub": "user_01H", "org_id": "org_01H"}
	with := func(extra map[string]any) map[string]any {
		all := maps.Clone(user)
		maps.Copy(all, extra)
		return all
	}
	valid := idp.token(t, user)

	cases := map[string]http.Header{
		"no credentials":           {},
		"another scheme":           {"Authorization": {"Basic " + valid}},
		"an empty bearer token":    {"Authorization": {"Bearer "}},
		"something not a token":    bearer("not.a.token"),
		"a tampered token":         bearer(valid[:len(valid)-4] + "AAAA"),
		"an issuer nobody trusts":  bearer(stranger.token(t, user)),
		"a forged issuer":          bearer(stranger.token(t, with(map[string]any{"iss": idp.url}))),
		"another audience":         bearer(idp.token(t, with(map[string]any{"aud": "filament"}))),
		"an expired token":         bearer(idp.token(t, with(map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}))),
		"a user with no tenant":    bearer(idp.token(t, map[string]any{"sub": "user_01H"})),
		"a user token, no subject": bearer(idp.token(t, map[string]any{"org_id": "org_01H"})),
		"a service with no name":   bearer(cluster.token(t, nil)),
	}
	for name, header := range cases {
		t.Run(name, func(t *testing.T) {
			if got, err := a.Authenticate(t.Context(), header); err == nil {
				t.Errorf("authenticated as %+v, want an error", got)
			}
		})
	}
}

// A token is verified against the issuer it names and no other, so a slow
// identity provider cannot hold up a product's calls.
func TestAuthenticateAsksOnlyTheTokensIssuer(t *testing.T) {
	idp, cluster := newIssuer(t), newIssuer(t)
	a := authenticator(t, idp, cluster)
	token := cluster.token(t, map[string]any{"sub": "system:serviceaccount:t-123:filament"})
	if _, err := a.Authenticate(t.Context(), bearer(token)); err != nil {
		t.Fatal(err)
	}
	if n := idp.keyFetches.Load(); n != 0 {
		t.Errorf("a cluster token fetched the identity provider's keys %d times, want 0", n)
	}
	if n := cluster.keyFetches.Load(); n == 0 {
		t.Error("the cluster token was not checked against the cluster's keys")
	}
}

// Google names itself with or without the scheme in its tokens, and the
// verifier accepts both. Choosing a verifier must not get in its way.
func TestGoogleIssuerForms(t *testing.T) {
	const googleIssuer = "https://accounts.google.com"
	google := newIssuer(t)
	// Discover from the test issuer, but verify its tokens as Google's.
	ctx := gooidc.InsecureIssuerURLContext(t.Context(), googleIssuer)
	caller, err := userCaller(Options{TenantClaim: "hd"})
	if err != nil {
		t.Fatal(err)
	}
	users, err := trust(ctx, google.url, audience, caller)
	if err != nil {
		t.Fatal(err)
	}
	a := &Authenticator{users: users}

	want := identity.Caller{Subject: engine.Subject{Type: engine.User, ID: "1234"}, Tenant: "example.com"}
	for _, name := range []string{googleIssuer, "accounts.google.com"} {
		token := google.token(t, map[string]any{"iss": name, "sub": "1234", "hd": "example.com"})
		got, err := a.Authenticate(t.Context(), bearer(token))
		if err != nil || got != want {
			t.Errorf("issuer %q: caller = %+v, %v; want %+v", name, got, err, want)
		}
	}
}

// With only a service issuer configured, no other token is accepted.
func TestServiceIssuerOnly(t *testing.T) {
	idp, cluster := newIssuer(t), newIssuer(t)
	a, err := New(t.Context(), Options{ServiceIssuer: cluster.url, Audience: audience})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Authenticate(t.Context(), bearer(cluster.token(t, map[string]any{"sub": "filament"}))); err != nil {
		t.Errorf("a service token was refused: %v", err)
	}
	if got, err := a.Authenticate(t.Context(), bearer(idp.token(t, map[string]any{"sub": "user_01H", "org_id": "org_01H"}))); err == nil {
		t.Errorf("a token from another issuer authenticated as %+v", got)
	}
}

// The subject claim is configurable, for providers whose stable user id is
// not in sub.
func TestSubjectClaim(t *testing.T) {
	idp := newIssuer(t)
	a, err := New(t.Context(), Options{Issuer: idp.url, Audience: audience, SubjectClaim: "oid", TenantClaim: "tid"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.Authenticate(t.Context(), bearer(idp.token(t, map[string]any{"sub": "pairwise", "oid": "user-1", "tid": "t-123"})))
	want := identity.Caller{Subject: engine.Subject{Type: engine.User, ID: "user-1"}, Tenant: "t-123"}
	if err != nil || got != want {
		t.Errorf("caller = %+v, %v; want %+v", got, err, want)
	}
}

func TestNewRefusesBadOptions(t *testing.T) {
	idp := newIssuer(t)
	cases := map[string]Options{
		"no issuer at all":          {Audience: audience},
		"no audience":               {Issuer: idp.url, TenantClaim: "org_id"},
		"no tenant claim":           {Issuer: idp.url, Audience: audience},
		"a service rule, no value":  {Issuer: idp.url, Audience: audience, TenantClaim: "org_id", ServiceRule: "idtyp"},
		"a service rule, no issuer": {ServiceIssuer: idp.url, Audience: audience, ServiceRule: "idtyp=app"},
		"one issuer for both":       {Issuer: idp.url, ServiceIssuer: idp.url, Audience: audience, TenantClaim: "org_id"},
		"an issuer that is down":    {Issuer: "http://127.0.0.1:1", Audience: audience, TenantClaim: "org_id"},
	}
	for name, o := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New(t.Context(), o); err == nil {
				t.Error("New accepted the options")
			} else if !strings.HasPrefix(err.Error(), "identity/oidc: ") {
				t.Errorf("error %q does not name the package", err)
			}
		})
	}
}

// The UI signs in with the users' issuer, so it learns the endpoints it calls
// from the same discovery the API trusts.
func TestUserEndpoints(t *testing.T) {
	idp, cluster := newIssuer(t), newIssuer(t)
	if got, want := authenticator(t, idp, cluster).UserEndpoints(), []string{idp.url + "/token"}; !slices.Equal(got, want) {
		t.Errorf("UserEndpoints() = %v, want %v", got, want)
	}
	services, err := New(t.Context(), Options{ServiceIssuer: cluster.url, Audience: audience})
	if err != nil {
		t.Fatal(err)
	}
	if got := services.UserEndpoints(); got != nil {
		t.Errorf("UserEndpoints() with no users' issuer = %v", got)
	}
}
