package latchkey

import (
	"connectrpc.com/connect"

	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
)

// Remote is the Latchkey service at an address, as an Authorizer and a
// Purger. Pass an httpClient that authenticates as the product's service,
// since only a domain owner may check other subjects or purge.
type Remote struct {
	latchkeyv1connect.AuthorizationServiceClient
	latchkeyv1connect.BindingServiceClient
}

var (
	_ Authorizer = (*Remote)(nil)
	_ Purger     = (*Remote)(nil)
)

// NewRemote returns the service at addr, such as Config.Addr.
func NewRemote(httpClient connect.HTTPClient, addr string, opts ...connect.ClientOption) *Remote {
	return &Remote{
		AuthorizationServiceClient: latchkeyv1connect.NewAuthorizationServiceClient(httpClient, addr, opts...),
		BindingServiceClient:       latchkeyv1connect.NewBindingServiceClient(httpClient, addr, opts...),
	}
}

// HandlerOption installs the interceptor on a Connect handler:
// connect.WithInterceptors(ic).
func (ic *Interceptor) HandlerOption() connect.HandlerOption {
	return connect.WithInterceptors(ic)
}
