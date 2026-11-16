// Package identity builds the authenticator for Latchkey's own callers from
// the environment. LATCHKEY_OIDC_ISSUER is the users' identity provider, with
// LATCHKEY_OIDC_SUBJECT_CLAIM, LATCHKEY_OIDC_TENANT_CLAIM and
// LATCHKEY_OIDC_SERVICE_RULE saying how to read its tokens.
// LATCHKEY_SERVICE_ISSUER is the issuer of product tokens. Every token must
// carry LATCHKEY_OIDC_AUDIENCE.
package identity

import (
	"context"
	"os"

	"github.com/galaxy-io/latchkey/identity"
	"github.com/galaxy-io/latchkey/identity/oidc"
)

// FromEnv builds the OIDC authenticator. It fails when no issuer is
// configured, because Latchkey never serves unauthenticated calls.
func FromEnv(ctx context.Context) (identity.Authenticator, error) {
	a, err := oidc.New(ctx, oidc.Options{
		Issuer:        os.Getenv("LATCHKEY_OIDC_ISSUER"),
		Audience:      os.Getenv("LATCHKEY_OIDC_AUDIENCE"),
		SubjectClaim:  os.Getenv("LATCHKEY_OIDC_SUBJECT_CLAIM"),
		TenantClaim:   os.Getenv("LATCHKEY_OIDC_TENANT_CLAIM"),
		ServiceRule:   os.Getenv("LATCHKEY_OIDC_SERVICE_RULE"),
		ServiceIssuer: os.Getenv("LATCHKEY_SERVICE_ISSUER"),
	})
	if err != nil {
		return nil, err
	}
	return a, nil
}
