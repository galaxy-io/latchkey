package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// runtimeConfigElementID is the JSON script in index.html that carries
// Config, read by the standalone host.
const runtimeConfigElementID = "latchkey-runtime-config"

// products are the Galaxy products a deployment can point at each other,
// each configured by GALAXY_<PRODUCT>_URL.
var products = []string{"alchemy", "filament", "latchkey"}

// Config is what the server tells the UI at runtime. It is written into
// index.html as JSON, so one UI build serves every deployment.
type Config struct {
	// ProductURLs maps a Galaxy product to where its UI is served. Products
	// link to each other through it and send people back only to these.
	ProductURLs map[string]string `json:"products,omitempty"`
	// OIDC is how the UI signs in standalone. Nil leaves sign-in off, as
	// when the UI runs on its mock or behind an edge that signs callers.
	OIDC *OIDC `json:"oidc,omitempty"`
}

// OIDC is the identity provider the UI signs in with: the authorization code
// flow with PKCE, as a public client. The access token it gets is the bearer
// token the API verifies, so its claims are read with the API's claim names.
type OIDC struct {
	Issuer       string `json:"issuer"`
	ClientID     string `json:"clientId"`
	TenantClaim  string `json:"tenantClaim"`
	SubjectClaim string `json:"subjectClaim"`
	// Audience is the API's, which the UI requests for its access token.
	// Some providers issue a token the API cannot verify without it.
	Audience string `json:"audience"`
	// Endpoints are the provider's URLs the page calls besides discovery,
	// such as its token endpoint, which may be on another host. The server
	// fills them from the issuer's discovery document.
	Endpoints []string `json:"-"`
}

// origins are the origins the page may call to sign in: the issuer's and its
// endpoints', sorted, each once.
func (o *OIDC) origins() []string {
	if o == nil {
		return nil
	}
	origins := make([]string, 0, 1+len(o.Endpoints))
	for _, raw := range append([]string{o.Issuer}, o.Endpoints...) {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			continue
		}
		origins = append(origins, u.Scheme+"://"+u.Host)
	}
	slices.Sort(origins)
	return slices.Compact(origins)
}

// ProductURLsFromEnv reads GALAXY_<PRODUCT>_URL for every product and leaves
// out the unset ones. The error names every invalid variable.
func ProductURLsFromEnv(getenv func(string) string) (map[string]string, error) {
	urls := map[string]string{}
	var problems []string
	for _, product := range products {
		name := "GALAXY_" + strings.ToUpper(product) + "_URL"
		raw := getenv(name)
		if raw == "" {
			continue
		}
		u, err := parseProductURL(raw)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		urls[product] = u
	}
	if len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "; "))
	}
	return urls, nil
}

// parseProductURL checks that s is an absolute http or https URL without
// credentials, query or fragment and returns it without a trailing slash.
func parseProductURL(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil {
		return "", err
	}
	isBase := (u.Scheme == "http" || u.Scheme == "https") &&
		u.Host != "" && u.User == nil && u.Opaque == "" &&
		u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
	if !isBase {
		return "", fmt.Errorf("%q is not an absolute http or https URL without query or fragment", s)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// renderIndex writes cfg into index.html as a JSON script before </head>.
// json.Marshal escapes <, > and &, so the JSON cannot close the script.
func renderIndex(index []byte, cfg Config) ([]byte, error) {
	head := []byte("</head>")
	if !bytes.Contains(index, head) {
		return nil, errors.New("index.html has no </head> to write the runtime config before")
	}
	config, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	script := fmt.Appendf(nil, `<script type="application/json" id="%s">%s</script>`, runtimeConfigElementID, config)
	return bytes.Replace(index, head, append(script, head...), 1), nil
}
