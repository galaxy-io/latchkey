// Package oidc authenticates Latchkey's callers by OIDC bearer token: users
// by a token from their identity provider, and products by a token from the
// platform they run on, such as a Kubernetes service account token.
package oidc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
)

// Options name the issuers to trust and how their tokens map to a caller.
// At least one issuer is required, and the two must differ.
type Options struct {
	// Issuer is the users' identity provider. Its tokens are users in the
	// tenant TenantClaim names, unless ServiceRule marks one as an app.
	Issuer string
	// Audience is the audience every token must carry. Required.
	Audience string
	// SubjectClaim names the user, "sub" when empty.
	SubjectClaim string
	// TenantClaim names the user's tenant, such as "org_id". Required with
	// Issuer.
	TenantClaim string
	// ServiceRule is a claim=value pair that marks a token from Issuer as an
	// app's own, such as "idtyp=app". Optional.
	ServiceRule string
	// ServiceIssuer issues tokens to products and other services, such as a
	// cluster's service account issuer. Its tokens are services with no
	// tenant.
	ServiceIssuer string
}

// keyTimeout bounds each request for an issuer's discovery document or keys.
const keyTimeout = 10 * time.Second

// signingAlgorithms are the algorithms a token may be signed with, all
// asymmetric. Each verifier narrows them to what its issuer advertises.
var signingAlgorithms = []jose.SignatureAlgorithm{
	jose.RS256, jose.RS384, jose.RS512,
	jose.ES256, jose.ES384, jose.ES512,
	jose.PS256, jose.PS384, jose.PS512,
	jose.EdDSA,
}

// Authenticator verifies bearer tokens against the configured issuers.
type Authenticator struct {
	users         *issuer // the identity provider; nil when none is configured
	services      *issuer // the service issuer; nil when none is configured
	serviceIssuer string
}

var _ identity.Authenticator = (*Authenticator)(nil)

// issuer is one trusted issuer and how a token it signed maps to a caller.
type issuer struct {
	verifier  *gooidc.IDTokenVerifier
	caller    func(*gooidc.IDToken) (identity.Caller, error)
	endpoints []string // the endpoints a browser client calls, from discovery
}

// New discovers each issuer's signing keys and returns the authenticator.
// ctx bounds discovery only. Keys are fetched again as issuers rotate them.
func New(ctx context.Context, o Options) (*Authenticator, error) {
	switch {
	case o.Issuer == "" && o.ServiceIssuer == "":
		return nil, errors.New("identity/oidc: an issuer is required")
	case o.Issuer == o.ServiceIssuer:
		return nil, errors.New("identity/oidc: the issuer and the service issuer must differ")
	case o.Audience == "":
		return nil, errors.New("identity/oidc: an audience is required")
	case o.Issuer == "" && o.ServiceRule != "":
		return nil, errors.New("identity/oidc: the service rule needs an issuer")
	}
	a := &Authenticator{serviceIssuer: o.ServiceIssuer}
	// Each provider keeps this client to refresh its keys. A refresh outlives
	// the request that started it, so it needs a timeout of its own.
	ctx = gooidc.ClientContext(ctx, &http.Client{Timeout: keyTimeout})
	if o.Issuer != "" {
		caller, err := userCaller(o)
		if err != nil {
			return nil, err
		}
		if a.users, err = trust(ctx, o.Issuer, o.Audience, caller); err != nil {
			return nil, err
		}
	}
	if o.ServiceIssuer != "" {
		services, err := trust(ctx, o.ServiceIssuer, o.Audience, serviceCaller)
		if err != nil {
			return nil, err
		}
		a.services = services
	}
	return a, nil
}

// trust discovers the issuer at url and returns it with its verifier.
func trust(ctx context.Context, url, audience string, caller func(*gooidc.IDToken) (identity.Caller, error)) (*issuer, error) {
	provider, err := gooidc.NewProvider(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("identity/oidc: discover %s: %w", url, err)
	}
	var discovered struct {
		Token      string `json:"token_endpoint"`
		UserInfo   string `json:"userinfo_endpoint"`
		Revocation string `json:"revocation_endpoint"`
	}
	if err := provider.Claims(&discovered); err != nil {
		return nil, fmt.Errorf("identity/oidc: discover %s: %w", url, err)
	}
	var endpoints []string
	for _, e := range []string{discovered.Token, discovered.UserInfo, discovered.Revocation} {
		if e != "" {
			endpoints = append(endpoints, e)
		}
	}
	return &issuer{verifier: provider.Verifier(&gooidc.Config{ClientID: audience}), caller: caller, endpoints: endpoints}, nil
}

// UserEndpoints are the users' issuer's token, userinfo and revocation
// endpoints, as its discovery document names them. A browser client signing
// in with the issuer calls them. Nil when no users' issuer is configured.
func (a *Authenticator) UserEndpoints() []string {
	if a.users == nil {
		return nil
	}
	return slices.Clone(a.users.endpoints)
}

// Authenticate verifies the request's bearer token: its signature, issuer,
// audience and expiry.
func (a *Authenticator) Authenticate(ctx context.Context, header http.Header) (identity.Caller, error) {
	scheme, raw, _ := strings.Cut(header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || raw == "" {
		return identity.Caller{}, errors.New("identity/oidc: no bearer token")
	}
	// A token naming the service issuer is the service verifier's alone, so
	// a product's call never waits on the identity provider's keys. Every
	// other token is the identity provider's to verify, issuer included.
	iss := a.users
	if a.services != nil && unverifiedIssuer(raw) == a.serviceIssuer {
		iss = a.services
	}
	if iss == nil {
		return identity.Caller{}, errors.New("identity/oidc: token is not from the configured issuer")
	}
	token, err := iss.verifier.Verify(ctx, raw)
	if err != nil {
		return identity.Caller{}, fmt.Errorf("identity/oidc: %w", err)
	}
	return iss.caller(token)
}

// unverifiedIssuer reads the issuer a token names, before anything about
// the token is verified. It is empty when raw is not a signed token.
func unverifiedIssuer(raw string) string {
	token, err := jwt.ParseSigned(raw, signingAlgorithms)
	if err != nil {
		return ""
	}
	var claims jwt.Claims
	if err := token.UnsafeClaimsWithoutVerification(&claims); err != nil {
		return ""
	}
	return claims.Issuer
}

// userCaller maps a token from the users' identity provider to its caller,
// as o configures.
func userCaller(o Options) (func(*gooidc.IDToken) (identity.Caller, error), error) {
	if o.TenantClaim == "" {
		return nil, errors.New("identity/oidc: a tenant claim is required with an issuer")
	}
	subjectClaim := cmp.Or(o.SubjectClaim, "sub")
	appClaim, appValue, _ := strings.Cut(o.ServiceRule, "=")
	if o.ServiceRule != "" && (appClaim == "" || appValue == "") {
		return nil, fmt.Errorf("identity/oidc: service rule %q is not claim=value", o.ServiceRule)
	}
	return func(token *gooidc.IDToken) (identity.Caller, error) {
		var claims map[string]any
		if err := token.Claims(&claims); err != nil {
			return identity.Caller{}, fmt.Errorf("identity/oidc: claims: %w", err)
		}
		id, _ := claims[subjectClaim].(string)
		if id == "" {
			return identity.Caller{}, fmt.Errorf("identity/oidc: token has no %s claim", subjectClaim)
		}
		tenant, _ := claims[o.TenantClaim].(string)
		if appClaim != "" && claims[appClaim] == appValue {
			return identity.Caller{Subject: engine.Subject{Type: engine.Service, ID: id}, Tenant: tenant}, nil
		}
		if tenant == "" {
			return identity.Caller{}, fmt.Errorf("identity/oidc: user token has no %s claim", o.TenantClaim)
		}
		return identity.Caller{Subject: engine.Subject{Type: engine.User, ID: id}, Tenant: tenant}, nil
	}, nil
}

// serviceCaller maps a token from the service issuer to its caller: the
// service its subject names, in no tenant.
func serviceCaller(token *gooidc.IDToken) (identity.Caller, error) {
	if token.Subject == "" {
		return identity.Caller{}, errors.New("identity/oidc: service token has no sub claim")
	}
	return identity.Caller{Subject: engine.Subject{Type: engine.Service, ID: token.Subject}}, nil
}
