// Package gateway authenticates people by the assertion a gateway in front
// of Latchkey signs for each call, as Galaxy Cloud's Edge does, in place of
// their own token.
package gateway

import (
	"context"
	"net/http"

	"github.com/galaxy-io/modules/identity/proxy"

	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
)

// Authenticator tells people from the gateway's assertions and everyone else
// from their bearer tokens.
//
// A request that carries an assertion is judged by it alone, so a bad one is
// never rescued by a good token. An assertion is good for one procedure and
// at most five minutes. Its caller acts inside the tenant it names, even a
// service, so it never holds an owner's or operator's rights.
type Authenticator struct {
	assertions *proxy.Authenticator
	tokens     identity.Authenticator
}

var _ identity.Authenticator = (*Authenticator)(nil)

// New trusts assertions issuer signs for audience, and leaves requests
// without one to tokens, which must not trust issuer too. It fetches no keys: they are fetched on first use
// and again as the gateway rotates them.
func New(ctx context.Context, issuer proxy.Issuer, audience string, tokens identity.Authenticator) (*Authenticator, error) {
	assertions, err := proxy.New(ctx, proxy.Options{Gateway: issuer, Audience: audience, Procedures: true})
	if err != nil {
		return nil, err
	}
	return &Authenticator{assertions: assertions, tokens: tokens}, nil
}

// Authenticate resolves the request's caller.
func (a *Authenticator) Authenticate(ctx context.Context, header http.Header) (identity.Caller, error) {
	if len(header.Values(proxy.AssertionHeader)) == 0 {
		return a.tokens.Authenticate(ctx, header)
	}
	c, err := a.assertions.Authenticate(proxy.WithProcedure(ctx, identity.Procedure(ctx)), header)
	if err != nil {
		return identity.Caller{}, err
	}
	subject := engine.Subject{Type: engine.User, ID: c.UserID}
	if c.Service != "" {
		subject = engine.Subject{Type: engine.Service, ID: c.Service}
	}
	return identity.Caller{Subject: subject, Tenant: c.TenantExternalID}, nil
}
