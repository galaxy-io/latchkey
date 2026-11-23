package latchkey

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"connectrpc.com/connect"
)

// Mux is where Handle mounts a handler: an *http.ServeMux, or any router
// with the same Handle method.
type Mux interface {
	Handle(pattern string, handler http.Handler)
}

// Handle builds a Connect service handler with the interceptor and mounts it
// on mux, so every handler mounted through it is checked. newHandler is the
// generated constructor, such as filamentv1connect.NewPipelineServiceHandler,
// and svc the product's implementation of its service interface. svc is
// taken as any, since Go would not infer the interface from a concrete
// implementation, and Handle refuses one that does not implement it. The
// interceptor goes after opts, so the product's own interceptors, such as its
// authentication, run first. Handle also refuses a service the Registration
// does not know, which would deny every call.
func Handle[S any](mux Mux, ic *Interceptor, newHandler func(S, ...connect.HandlerOption) (string, http.Handler), svc any, opts ...connect.HandlerOption) error {
	if ic == nil {
		return errors.New("latchkey: no Interceptor")
	}
	impl, ok := svc.(S)
	if !ok {
		return fmt.Errorf("latchkey: %T does not implement the service %T is for", svc, newHandler)
	}
	path, handler := newHandler(impl, slices.Concat(opts, []connect.HandlerOption{ic.HandlerOption()})...)
	if !ic.serves(path) {
		return fmt.Errorf("latchkey: %s is not a registered service", strings.Trim(path, "/"))
	}
	mux.Handle(path, handler)
	return nil
}

// serves reports whether path, /pkg.Service/, holds a registered method.
func (ic *Interceptor) serves(path string) bool {
	for procedure := range ic.methods {
		if strings.HasPrefix(procedure, path) {
			return true
		}
	}
	return false
}
