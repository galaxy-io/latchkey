package latchkey

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// pipelinesHandler stands in for a generated service interface, and
// pipelinesImpl for the product's concrete implementation of it.
type pipelinesHandler interface{ Name() string }

type pipelinesImpl struct{}

func (*pipelinesImpl) Name() string { return "pipelines" }

// newPipelines stands in for a generated constructor such as
// filamentv1connect.NewPipelineServiceHandler: it takes the interface and
// serves Update and Get on one mux, with the options it is given.
func newPipelines(path string) func(pipelinesHandler, ...connect.HandlerOption) (string, http.Handler) {
	return func(_ pipelinesHandler, opts ...connect.HandlerOption) (string, http.Handler) {
		mux := http.NewServeMux()
		for _, p := range []string{pUpdate, pGet} {
			mux.Handle(p, connect.NewUnaryHandler(p, func(context.Context, *connect.Request[latchkeyv1.CheckRequest]) (*connect.Response[latchkeyv1.CheckResponse], error) {
				return connect.NewResponse(&latchkeyv1.CheckResponse{}), nil
			}, opts...))
		}
		return path, mux
	}
}

// authenticate is a product's own interceptor: it reads the caller from a
// header into the context, as Filament's does.
func authenticate() connect.Interceptor {
	return connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			return next(context.WithValue(ctx, userKey{}, req.Header().Get("X-User")), req)
		}
	})
}

// Handle mounts a service with the interceptor after the product's own
// options, and refuses a service the Registration does not know.
func TestHandle(t *testing.T) {
	h := serve(t, ModeRemote, newAuthorizer("filament.pipeline/update/p1"))
	mux := http.NewServeMux()
	// A concrete implementation, as a product holds it.
	if err := Handle(mux, h.ic, newPipelines("/enf.v1.Pipelines/"), &pipelinesImpl{}, connect.WithInterceptors(authenticate())); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	call := func(user string) error {
		c := connect.NewClient[latchkeyv1.CheckRequest, latchkeyv1.CheckResponse](srv.Client(), srv.URL+pUpdate)
		req := connect.NewRequest(id("p1"))
		if user != "" {
			req.Header().Set("X-User", user)
		}
		_, err := c.CallUnary(t.Context(), req)
		return err
	}
	wantCode(t, call(""), connect.CodeUnauthenticated)
	wantCode(t, call("alice"), 0) // the product's interceptor ran first

	err := Handle(http.NewServeMux(), h.ic, newPipelines("/other.v1.Things/"), &pipelinesImpl{})
	if err == nil || !strings.Contains(err.Error(), "other.v1.Things is not a registered service") {
		t.Errorf("err = %v", err)
	}
	if err := Handle(http.NewServeMux(), nil, newPipelines("/enf.v1.Pipelines/"), &pipelinesImpl{}); err == nil {
		t.Error("Handle accepted a nil Interceptor")
	}
	if err := Handle(http.NewServeMux(), h.ic, newPipelines("/enf.v1.Pipelines/"), "not a service"); err == nil || !strings.Contains(err.Error(), "does not implement") {
		t.Errorf("a value that is not the service = %v", err)
	}
}
