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
	Authenticate(ctx context.Context, header http.Header) (Caller, error)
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
	// caller with one may read but never write through the management API.
	// No built-in authenticator sets it yet. The Galaxy Cloud edge will.
	Impersonator string
}
