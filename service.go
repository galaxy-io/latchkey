package latchkey

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
)

// Service is a product's link to the Latchkey service, read from the
// environment: the mode and, in shadow and remote mode, clients of the
// service that authenticate as the product.
type Service struct {
	// Mode is LATCHKEY_MODE.
	Mode Mode

	reg     *Registration
	remote  *Remote // nil in off mode
	domains latchkeyv1connect.DomainServiceClient
	tenants latchkeyv1connect.TenantServiceClient // nil in off mode
}

// ServiceFromEnv reads the product's Latchkey settings with getenv, such as
// os.Getenv, as ConfigFromEnv does: LATCHKEY_MODE and LATCHKEY_ADDR. In
// shadow and remote mode it also reads LATCHKEY_TOKEN_FILE, the file holding
// the token the product calls Latchkey with as its own service, such as a
// projected Kubernetes service account token. The file must be readable at
// startup, and is read again on every call, so a token rotated in place is
// picked up. identityConfigured is whether the product has an identity
// provider. Embedded mode is refused: it runs Latchkey in process, which the
// embedded package sets up.
func ServiceFromEnv(reg *Registration, getenv func(string) string, identityConfigured bool) (*Service, error) {
	if reg == nil {
		return nil, errors.New("latchkey: no Registration")
	}
	cfg, err := ConfigFromEnv(getenv, identityConfigured)
	if err != nil {
		return nil, err
	}
	s := &Service{Mode: cfg.Mode, reg: reg}
	switch cfg.Mode {
	case ModeOff:
		return s, nil
	case ModeEmbedded:
		return nil, errors.New("LATCHKEY_MODE: embedded runs Latchkey inside the product, which the embedded package sets up, not ServiceFromEnv")
	}
	path := getenv("LATCHKEY_TOKEN_FILE")
	if path == "" {
		return nil, fmt.Errorf("LATCHKEY_TOKEN_FILE: must be set in %s mode", cfg.Mode)
	}
	token, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("LATCHKEY_TOKEN_FILE: %w", err)
	}
	if strings.TrimSpace(string(token)) == "" {
		return nil, fmt.Errorf("LATCHKEY_TOKEN_FILE: %s is empty", path)
	}
	client := &http.Client{
		Transport: bearerFile{path: path, next: http.DefaultTransport},
		// bearerFile adds the token on every hop, so a redirect is refused:
		// the token goes only to LATCHKEY_ADDR.
		CheckRedirect: func(r *http.Request, _ []*http.Request) error {
			return fmt.Errorf("LATCHKEY_ADDR redirected to %s, which is not followed", r.URL.Redacted())
		},
	}
	s.remote = NewRemote(client, cfg.Addr)
	s.domains = latchkeyv1connect.NewDomainServiceClient(client, cfg.Addr)
	s.tenants = latchkeyv1connect.NewTenantServiceClient(client, cfg.Addr)
	return s, nil
}

// Interceptor builds the Registration's interceptor for s's mode, asking the
// Latchkey service and purging the bindings of deleted resources through
// it. caller may be nil in off mode. opts come after s's own, so a product
// option wins.
func (s *Service) Interceptor(caller CallerFunc, opts ...InterceptorOption) (*Interceptor, error) {
	if s.remote == nil {
		return s.reg.Interceptor(ModeOff, nil, nil, opts...)
	}
	return s.reg.Interceptor(s.Mode, s.remote, caller, append([]InterceptorOption{WithPurger(s.remote)}, opts...)...)
}

// Run pushes the Registration's kinds to Latchkey, retrying with backoff
// until Latchkey accepts them or ctx ends, as PushUntilDone does. Products
// run it in its own goroutine at startup. In off mode it returns at once.
func (s *Service) Run(ctx context.Context) {
	if s.domains == nil {
		return
	}
	s.reg.PushUntilDone(ctx, s.domains)
}

// Ready is the product's readiness check. In remote mode the product is
// ready once Latchkey has accepted its kinds, since until then every check
// denies. Off and shadow mode never hold traffic back.
func (s *Service) Ready() error {
	if s.Mode != ModeRemote || s.reg.Ready() {
		return nil
	}
	return fmt.Errorf("latchkey has not accepted the %s kinds yet", s.reg.Domain())
}

// Tenants is the Latchkey service's TenantService, authenticated as the
// product, for provisioning tenants such as EnsureTenant on sign-up. Shadow
// mode provisions too, so its decisions match what remote would enforce. It
// is nil in off mode.
func (s *Service) Tenants() latchkeyv1connect.TenantServiceClient {
	return s.tenants
}

// bearerFile authenticates each request with the token in a file. It reads
// the file every time, since the platform rotates the token in place.
type bearerFile struct {
	path string
	next http.RoundTripper
}

// RoundTrip sends r with the file's token, or fails without sending it when
// the file cannot be read.
func (b bearerFile) RoundTrip(r *http.Request) (*http.Response, error) {
	token, err := os.ReadFile(b.path)
	if err != nil {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, fmt.Errorf("read LATCHKEY_TOKEN_FILE: %w", err)
	}
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	return b.next.RoundTrip(r)
}
