// Package identity is how Latchkey learns who is calling its own API. An
// Authenticator verifies a request's credentials; what the caller may then
// do is the server's decision, not this package's.
package identity

import (
	"context"
	"net/http"

	"github.com/galaxy-io/latchkey/engine"
)

// Authenticator resolves the credentials on a request to its caller.
// identity/oidc is the built-in one, and a deployment can supply its own.
type Authenticator interface {
	// Authenticate resolves the credentials in a request's headers, such as
	// a bearer token, to the caller. Any error means the request is
	// unauthenticated: it carried no credentials, or they were not valid.
	// Procedure(ctx) is the RPC being called.
	Authenticate(ctx context.Context, header http.Header) (Caller, error)
}

type procedureKey struct{}

// WithProcedure names the RPC being called, for an Authenticator whose
// credentials are good for one RPC only.
func WithProcedure(ctx context.Context, procedure string) context.Context {
	return context.WithValue(ctx, procedureKey{}, procedure)
}

// Procedure is the RPC WithProcedure named, or empty.
func Procedure(ctx context.Context) string {
	procedure, _ := ctx.Value(procedureKey{}).(string)
	return procedure
}

// Caller is who is calling, as verified. It says nothing about what the
// caller may do.
type Caller struct {
	// Subject is a user, or a service calling on its own behalf. Its id must
	// be the one directory sync stores for it.
	Subject engine.Subject
	// Tenant is the caller's tenant. It is empty for a service that belongs
	// to none, such as a product checking on behalf of its users.
	Tenant string
	// Impersonator is the staff member acting as Subject, when one is. A
	// caller with one may read but never write through the API.
	// No built-in authenticator sets it yet.
	Impersonator string
}
