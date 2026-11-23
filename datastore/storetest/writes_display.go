package storetest

import (
	"encoding/json"
	"slices"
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

	const logo2 = "https://cdn.example.com/acme.svg"
	f.push(t, 1, datastore.DomainSpec{Version: "v1.3.0", LogoURL: logo2})
	f.wantDisplay(t, "Acme Flow", logo2, "Data pipeline")

	// A newer push renames the domain and a kind, and keeps the logo.
	renamed := named
	renamed.DisplayName = "Pipelines"
	f.push(t, 1, datastore.DomainSpec{Version: "v1.3.1", DisplayName: "Acme", Kinds: []engine.Kind{renamed}})
	f.wantDisplay(t, "Acme", logo2, "Pipelines")

	// A new owner leaves the display alone, and its audit entry says so.
	f.mustInstance(t, 1, func(tx datastore.InstanceTx) error {
		return tx.SetDomainOwners(t.Context(), map[string]engine.Subject{f.domain: {Type: engine.Service, ID: "new-owner"}})
	})
	f.wantDisplay(t, "Acme", logo2, "Pipelines")
	f.wantOwnerAudit(t, "Acme")

	// A domain with only a configured owner has never registered, so it is
	// not listed.
	unregistered := f.domain + "x"
	f.mustInstance(t, 1, func(tx datastore.InstanceTx) error {
		return tx.SetDomainOwners(t.Context(), map[string]engine.Subject{unregistered: f.owner()})
	})
	domains, _, err := f.s.ListDomains(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(domains, func(d datastore.Domain) bool { return d.Name == unregistered }) {
		t.Errorf("ListDomains lists %s, which has never registered", unregistered)
	}

	// The rules themselves are tested in datastore/internal/write. A store
	// refuses what they refuse and keeps nothing of it.
	for name, spec := range map[string]datastore.DomainSpec{
		"a bad display name": {DisplayName: " Acme"},
		"a bad logo":         {LogoURL: "javascript:alert(1)"},
		"a bad kind display name": {Kinds: []engine.Kind{{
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
	domains, rev, err := f.s.ListDomains(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, want, err := f.s.LoadKinds(t.Context()); err != nil || rev != want {
		t.Errorf("ListDomains read at instance revision %d, want %d (%v)", rev, want, err)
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

// wantOwnerAudit checks the newest domain.owner entry for the fixture's
// domain keeps the display name after the change.
func (f *fixture) wantOwnerAudit(t *testing.T, name string) {
	t.Helper()
	entries, _, err := f.s.ListInstanceAudit(t.Context(), datastore.AuditFilter{Entity: "domain"}, datastore.Page{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries { // newest first
		var after struct {
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
		}
		if e.Operation != "domain.owner" || json.Unmarshal(e.After, &after) != nil || after.Name != f.domain {
			continue
		}
		if after.DisplayName != name {
			t.Errorf("owner change after = %q, want %q", after.DisplayName, name)
		}
		return
	}
	t.Fatal("no domain.owner entry")
}
