package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
	cliauth "github.com/galaxy-io/latchkey/cmd/internal/cli/auth"
)

// tokenEnv overrides the stored token, for CI and scripts.
const tokenEnv = "LATCHKEY_TOKEN" //nolint:gosec // a variable name, not a credential

// session is the context a command runs against and the token it sends.
type session struct {
	context string
	server  string
	tenant  string
	profile string
	token   string
	// fromEnv says the token came from LATCHKEY_TOKEN, which logging in
	// does not change.
	fromEnv bool
}

// httpClient follows no redirects, so a token goes only to the context's
// server.
var httpClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// session resolves the selected context and its token. It fails before any
// call when there is no context or no token.
func (a *cliApp) session() (session, error) {
	current, err := a.contextRegistry().Resolve(a.contextName)
	if err != nil {
		return session{}, err
	}
	s := session{
		context: current.Name, server: current.Target.Server,
		tenant: current.Target.Tenant, profile: current.Target.AuthProfile,
	}
	if s.token = os.Getenv(tokenEnv); s.token != "" {
		s.fromEnv = true
		return s, nil
	}
	notLoggedIn := fmt.Errorf("context %s is not logged in, so run latchkey auth login --server %s --context %s", s.context, s.server, s.context)
	if s.profile == "" {
		return session{}, notLoggedIn
	}
	profile, err := cliauth.Store{Path: a.credentialsPath()}.Get(s.profile)
	switch {
	case errors.Is(err, cliauth.ErrProfileNotFound):
		return session{}, notLoggedIn
	case err != nil:
		return session{}, err
	}
	s.token = profile.Token
	return s, nil
}

// requireTenant returns the context's tenant, for tenant-scoped commands.
func (s session) requireTenant() (string, error) {
	if s.tenant != "" {
		return s.tenant, nil
	}
	fix := fmt.Sprintf("latchkey context add %s --server %s --tenant ID --force", s.context, s.server)
	if s.profile != "" {
		fix += " --auth-profile " + s.profile
	}
	return "", fmt.Errorf("context %q has no tenant, so set one with %s", s.context, fix)
}

// failed turns an error from a call into what to do about it.
func (s session) failed(err error) error {
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		if s.fromEnv {
			return fmt.Errorf("%s did not accept the token in %s, so refresh or unset it", s.server, tokenEnv)
		}
		return fmt.Errorf("%s did not accept the token for context %s, so run latchkey auth login --server %s --context %s", s.server, s.context, s.server, s.context)
	case connect.CodeUnavailable:
		return fmt.Errorf("reach %s: %w", s.server, err)
	default:
		return err
	}
}

func (s session) options() connect.ClientOption {
	header := "Bearer " + s.token
	return connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			req.Header().Set("Authorization", header)
			return next(ctx, req)
		}
	}))
}

func (s session) domains() latchkeyv1connect.DomainServiceClient {
	return latchkeyv1connect.NewDomainServiceClient(httpClient, s.server, s.options())
}

func (s session) tenants() latchkeyv1connect.TenantServiceClient {
	return latchkeyv1connect.NewTenantServiceClient(httpClient, s.server, s.options())
}

func (s session) authorization() latchkeyv1connect.AuthorizationServiceClient {
	return latchkeyv1connect.NewAuthorizationServiceClient(httpClient, s.server, s.options())
}

func (s session) groups() latchkeyv1connect.GroupServiceClient {
	return latchkeyv1connect.NewGroupServiceClient(httpClient, s.server, s.options())
}

func (s session) audit() latchkeyv1connect.AuditServiceClient {
	return latchkeyv1connect.NewAuditServiceClient(httpClient, s.server, s.options())
}

// parseSubject reads user:<id> or service:<id>.
func parseSubject(text string) (*latchkeyv1.Subject, error) {
	kind, id, _ := strings.Cut(text, ":")
	types := map[string]latchkeyv1.SubjectType{
		"user":    latchkeyv1.SubjectType_SUBJECT_TYPE_USER,
		"service": latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE,
	}
	typ, ok := types[kind]
	if !ok || id == "" {
		return nil, fmt.Errorf("subject %q must be user:<id> or service:<id>", text)
	}
	return &latchkeyv1.Subject{Type: typ, Id: id}, nil
}

// subjectText renders a subject as parseSubject reads it.
func subjectText(s *latchkeyv1.Subject) string {
	if s.GetType() == latchkeyv1.SubjectType_SUBJECT_TYPE_SERVICE {
		return "service:" + s.GetId()
	}
	return "user:" + s.GetId()
}
