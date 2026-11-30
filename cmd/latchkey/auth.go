package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	cliauth "github.com/galaxy-io/latchkey/cmd/internal/cli/auth"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/contexts"
)

func (a *cliApp) authCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Authenticate with a Latchkey server",
	}
	var server, tenant, token string
	login := &cobra.Command{
		Use:   "login",
		Short: "Log in with a bearer token from your identity provider",
		Long: `Log in with a bearer token from your identity provider.

The token is read from stdin unless --token is given, and is checked against
the server before it is kept. Logging in selects the context it makes, named
after the server unless --context names it. LATCHKEY_TOKEN, when set, is sent
instead of any stored token.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.authLogin(cmd.Context(), server, tenant, token)
		},
	}
	login.Flags().StringVar(&server, "server", "", "Latchkey server `URL`")
	login.Flags().StringVar(&tenant, "tenant", "", "Tenant `ID` that tenant-scoped commands act on")
	login.Flags().StringVar(&token, "token", "", "Bearer `TOKEN`, read from stdin when absent. Prefer stdin, which keeps it out of shell history")
	_ = login.MarkFlagRequired("server")
	cmd.AddCommand(
		login,
		&cobra.Command{
			Use:   "status",
			Short: "Show the current context's authentication state",
			Args:  cobra.NoArgs,
			RunE:  func(*cobra.Command, []string) error { return a.authStatus() },
		},
		&cobra.Command{
			Use:   "logout",
			Short: "Delete the current context's credentials",
			Args:  cobra.NoArgs,
			RunE:  func(*cobra.Command, []string) error { return a.authLogout() },
		},
	)
	return cmd
}

// authLogin verifies the token against the server before anything is kept:
// a failed login leaves no profile and no context behind. Logging in again
// to a context for the same server keeps its tenant unless --tenant
// changes it.
func (a *cliApp) authLogin(ctx context.Context, server, tenant, token string) error {
	server = strings.TrimRight(server, "/")
	if err := contexts.ValidateServer(server); err != nil {
		return err
	}
	if token == "" {
		var err error
		if token, err = promptSecret(a.input(), a.statusWriter(), "Token: "); err != nil {
			return err
		}
	}
	verify := session{server: server, token: token}
	if _, err := verify.domains().ListDomains(ctx, connect.NewRequest(&latchkeyv1.ListDomainsRequest{})); err != nil {
		if connect.CodeOf(err) == connect.CodeUnauthenticated {
			return fmt.Errorf("%s did not accept the token", server)
		}
		return fmt.Errorf("login to %s failed: %w", server, err)
	}

	registry := a.contextRegistry()
	name := a.contextName
	if name == "" {
		parsed, err := url.Parse(server)
		if err != nil {
			return err
		}
		if name, err = availableServerContextName(registry, serverContextName(parsed), server); err != nil {
			return err
		}
	}
	existing, err := registry.Resolve(name)
	replacing := err == nil
	if replacing && tenant == "" && existing.Target.Server == server {
		tenant = existing.Target.Tenant
	}
	profile, err := loginProfile(registry, name, server)
	if err != nil {
		return err
	}
	store := cliauth.Store{Path: a.credentialsPath()}
	credentials, err := store.Load()
	if err != nil {
		return err
	}
	previous, hadPrevious := credentials.Profiles[profile]
	if err := store.Put(profile, cliauth.Profile{Token: token}); err != nil {
		return err
	}
	if _, err := registry.SetAndUse(name, contexts.Target{Server: server, Tenant: tenant, AuthProfile: profile}); err != nil {
		return errors.Join(err, restoreAuthProfile(store, profile, previous, hadPrevious))
	}
	if replacing && existing.Target.AuthProfile != profile {
		if err := a.removeUnusedProfile(registry, existing.Target.AuthProfile); err != nil {
			return fmt.Errorf("logged in, but %w", err)
		}
	}
	return printSuccess(a.statusWriter(), fmt.Sprintf("Logged in to %s (context %s)", server, name))
}

// loginProfile picks the profile a login to context name for server stores
// its token under, so a fresh token never reaches another context or
// another server: the context's own profile when no other context shares it
// and the server is unchanged, else a new one. A new profile's name ends in
// random characters, so two logins running at once never pick the same one.
func loginProfile(registry *contexts.Registry, name, server string) (string, error) {
	items, err := registry.List()
	if err != nil {
		return "", err
	}
	users := map[string]int{}
	own := ""
	for _, item := range items {
		if item.Target.AuthProfile == "" {
			continue
		}
		users[item.Target.AuthProfile]++
		if item.Name == name && item.Target.Server == server {
			own = item.Target.AuthProfile
		}
	}
	if own != "" && users[own] == 1 {
		return own, nil
	}
	return name + "-" + strings.ToLower(rand.Text()[:8]), nil
}

func (a *cliApp) authStatus() error {
	current, err := a.contextRegistry().Resolve(a.contextName)
	if err != nil {
		return err
	}
	token := os.Getenv(tokenEnv)
	state := "from " + tokenEnv
	if token == "" {
		profile, err := cliauth.Store{Path: a.credentialsPath()}.Get(current.Target.AuthProfile)
		switch {
		case errors.Is(err, cliauth.ErrProfileNotFound):
			_, err := fmt.Fprintf(a.stdout, "Context %s is not logged in. Run latchkey auth login --server %s --context %s.\n",
				current.Name, current.Target.Server, current.Name)
			return err
		case errors.Is(err, cliauth.ErrCredentialsCorrupt):
			return fmt.Errorf("%w. Fix or remove it, then run latchkey auth login --server %s", err, current.Target.Server)
		case err != nil:
			return err
		}
		token, state = profile.Token, "stored"
	}
	// The expiry is read from the token, not checked with the server.
	if at, ok := cliauth.Expiry(token); ok {
		when := "valid until"
		if time.Now().After(at) {
			when = "expired at"
		}
		state += ", " + when + " " + at.Local().Format("2006-01-02 15:04")
	}
	for _, pair := range [][2]string{
		{"Context", current.Name},
		{"Server", current.Target.Server},
		{"Tenant", dash(current.Target.Tenant)},
		{"Token", state},
	} {
		if _, err := fmt.Fprintf(a.stdout, "%-7s  %s\n", pair[0], pair[1]); err != nil {
			return err
		}
	}
	return nil
}

func (a *cliApp) authLogout() error {
	registry := a.contextRegistry()
	current, err := registry.Resolve(a.contextName)
	if err != nil {
		return err
	}
	if current.Target.AuthProfile == "" {
		return fmt.Errorf("context %q holds no credentials", current.Name)
	}
	profile := current.Target.AuthProfile
	detached := current.Target
	detached.AuthProfile = ""
	if err := registry.Set(current.Name, detached); err != nil {
		return err
	}
	store := cliauth.Store{Path: a.credentialsPath()}
	if !a.profileInUse(registry, profile) {
		if err := store.Delete(profile); err != nil {
			return errors.Join(err, registry.Set(current.Name, current.Target))
		}
	}
	return printSuccess(a.statusWriter(), "Logged out of context "+current.Name)
}

func restoreAuthProfile(store cliauth.Store, name string, previous cliauth.Profile, existed bool) error {
	if existed {
		return store.Put(name, previous)
	}
	return store.Delete(name)
}

// serverContextName turns a server URL into a context name: its host and
// path, with every run of other characters made one dash.
func serverContextName(server *url.URL) string {
	raw := server.Host + strings.TrimRight(server.EscapedPath(), "/")
	var name strings.Builder
	separator := false
	for _, char := range raw {
		allowed := char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '.' || char == '_' || char == '-'
		if allowed {
			name.WriteRune(char)
			separator = false
		} else if !separator {
			name.WriteByte('-')
			separator = true
		}
	}
	result := strings.Trim(name.String(), ".-_")
	if result == "" {
		return "latchkey"
	}
	return result
}

// availableServerContextName returns the context already made for server,
// named base or base-N, else the first of base, base-2, base-3 that no
// context has.
func availableServerContextName(registry *contexts.Registry, base, server string) (string, error) {
	items, err := registry.List()
	if err != nil {
		return "", err
	}
	used := make(map[string]bool, len(items))
	for _, item := range items {
		used[item.Name] = true
		if item.Target.Server == server && (item.Name == base || numberedName(item.Name, base)) {
			return item.Name, nil
		}
	}
	candidate := base
	for suffix := 2; used[candidate]; suffix++ {
		candidate = fmt.Sprintf("%s-%d", base, suffix)
	}
	return candidate, nil
}

// numberedName reports whether name is base-N for some N of 2 or more.
func numberedName(name, base string) bool {
	n, ok := strings.CutPrefix(name, base+"-")
	suffix, err := strconv.Atoi(n)
	return ok && err == nil && suffix >= 2
}

// promptSecret reads one line, without echo on a terminal.
func promptSecret(in io.Reader, out io.Writer, label string) (string, error) {
	if _, err := fmt.Fprint(out, label); err != nil {
		return "", err
	}
	if file, ok := in.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		secret, err := term.ReadPassword(int(file.Fd()))
		if _, printErr := fmt.Fprintln(out); printErr != nil {
			return "", printErr
		}
		if err != nil {
			return "", err
		}
		return nonEmpty(string(secret))
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return nonEmpty(strings.TrimSpace(line))
}

func nonEmpty(value string) (string, error) {
	if value == "" {
		return "", errors.New("a token is required")
	}
	return value, nil
}
