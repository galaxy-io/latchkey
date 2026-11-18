package storetest

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Display names and logos decide nothing, but a push stores and audits
// them, and a push that leaves one empty keeps the stored one.
func testDisplayNames(t *testing.T, f *fixture) {
	pipeline := f.kinds(t)[f.kind("pipeline")]
	named := pipeline
	named.DisplayName = "Data pipeline"
	const logo = "https://example.com/acme.svg"

	if changed, _ := f.push(t, 1, datastore.DomainSpec{
		Version: "v1.1.0", Kinds: []engine.Kind{named}, DisplayName: "Acme Flow", LogoURL: logo,
	}); !changed {
		t.Error("a push naming the domain and a kind reported no change")
	}
	f.wantDisplay(t, "Acme Flow", logo, "Data pipeline")

	// Empty fields keep what is stored.
	if changed, _ := f.push(t, 0, datastore.DomainSpec{Version: "v1.2.0", Kinds: []engine.Kind{pipeline}}); changed {
		t.Error("a push with no display names changed something")
	}
	f.wantDisplay(t, "Acme Flow", logo, "Data pipeline")

	// An older push changes nothing, display names included.
	f.push(t, 0, datastore.DomainSpec{Version: "v1.0.0", DisplayName: "Old name"})
	f.wantDisplay(t, "Acme Flow", logo, "Data pipeline")

	svg := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	f.push(t, 1, datastore.DomainSpec{Version: "v1.3.0", LogoURL: svg})
	f.wantDisplay(t, "Acme Flow", svg, "Data pipeline")

	tooBig := "data:image/png;base64," + base64.StdEncoding.EncodeToString(make([]byte, 64<<10+1))
	for name, spec := range map[string]datastore.DomainSpec{
		"a padded name":                   {DisplayName: " Acme"},
		"a name over 64":                  {DisplayName: strings.Repeat("a", 65)},
		"a control character":             {DisplayName: "Ac\nme"},
		"an http logo":                    {LogoURL: "http://example.com/acme.svg"},
		"a logo with credentials":         {LogoURL: "https://user:secret@example.com/acme.svg"},
		"a script URL":                    {LogoURL: "javascript:alert(1)"},
		"a data URI that is not an image": {LogoURL: "data:text/html;base64,PGI+"},
		"a GIF":                           {LogoURL: "data:image/gif;base64,R0lGODlh"},
		"bad base64":                      {LogoURL: "data:image/png;base64,!!!"},
		"an image over 64 KiB":            {LogoURL: tooBig},
		"a kind name over 64": {Kinds: []engine.Kind{{
			Name: f.kind("pipeline"), Actions: pipeline.Actions, ResourceScoped: true, DisplayName: strings.Repeat("a", 65),
		}}},
	} {
		t.Run(name, func(t *testing.T) {
			spec.Version = "v1.4.0"
			f.pushErr(t, datastore.ErrInvalid, spec)
		})
	}
}

// wantDisplay checks the fixture domain's display name and logo, and its
// pipeline kind's display name.
func (f *fixture) wantDisplay(t *testing.T, name, logo, kind string) {
	t.Helper()
	domains, err := f.s.ListDomains(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got datastore.Domain
	for _, d := range domains {
		if d.Name == f.domain {
			got = d
		}
	}
	if got.DisplayName != name || got.LogoURL != logo {
		t.Errorf("domain = %q with logo %.40q, want %q with %.40q", got.DisplayName, got.LogoURL, name, logo)
	}
	if k := f.kinds(t)[f.kind("pipeline")]; k.DisplayName != kind {
		t.Errorf("pipeline display name = %q, want %q", k.DisplayName, kind)
	}
}
