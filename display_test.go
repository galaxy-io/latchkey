package latchkey

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// thing is one service with one kind, enough to register.
func thing(k *latchkeyv1.Kind) svc {
	return svc{name: "S", kinds: []*latchkeyv1.Kind{k}, methods: []rpc{{name: "M", requires: req(needs(update, "id"))}}}
}

func named(display, logo string) *latchkeyv1.Domain {
	return &latchkeyv1.Domain{Name: "filament", DisplayName: display, LogoUrl: logo}
}

func TestRegistrationPushesTheDomainOption(t *testing.T) {
	k := scoped(kind("filament.thing", read, update))
	k.DisplayName = "Thing"
	r, err := NewRegistration("filament", "1.0.0", servicesIn(t, file{domain: named("Filament", "https://cdn.example.com/f.svg")}, thing(k)))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.push.GetDisplayName(); got != "Filament" {
		t.Errorf("display name = %q", got)
	}
	if got := r.push.GetLogoUrl(); got != "https://cdn.example.com/f.svg" {
		t.Errorf("logo = %q", got)
	}
	if got := r.push.GetKinds()[0].GetDisplayName(); got != "Thing" {
		t.Errorf("kind display name = %q", got)
	}
	wantManifest(t, r)
}

// With no option, the push leaves the display empty, which keeps what the
// server has.
func TestRegistrationWithoutTheDomainOption(t *testing.T) {
	r, err := NewRegistration("filament", "1.0.0", servicesIn(t, file{}, thing(scoped(kind("filament.thing", read, update)))))
	if err != nil {
		t.Fatal(err)
	}
	if r.push.GetDisplayName() != "" || r.push.GetLogoUrl() != "" {
		t.Errorf("push = %v", r.push)
	}
}

// Files that agree, and files with no option beside one that has it, are
// fine. The push does not depend on the order the services are passed in.
func TestRegistrationReadsTheDomainOptionFromEveryFile(t *testing.T) {
	a := servicesIn(t, file{name: "a", domain: named("Filament", "")}, thing(scoped(kind("filament.a", read, update))))
	b := servicesIn(t, file{name: "b"}, svc{name: "T", kinds: []*latchkeyv1.Kind{scoped(kind("filament.b", read, update))}, methods: []rpc{{name: "M", requires: req(needs(update, "id"))}}})
	c := servicesIn(t, file{name: "c", domain: named("Filament", "")}, svc{name: "U", kinds: []*latchkeyv1.Kind{scoped(kind("filament.c", read, update))}, methods: []rpc{{name: "M", requires: req(needs(update, "id"))}}})
	for _, order := range [][]protoreflect.ServiceDescriptor{
		{b[0], a[0], c[0]}, {c[0], b[0], a[0]},
	} {
		r, err := NewRegistration("filament", "1.0.0", order)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.push.GetDisplayName(); got != "Filament" {
			t.Errorf("display name = %q", got)
		}
	}
}

// The display rules themselves are tested in datastore/internal/write, which
// holds the server's copy.
func TestRegistrationRefusesTheDomainOption(t *testing.T) {
	for _, tc := range []struct {
		name string
		f    file
		kind string // a kind display name
		want string
	}{
		{name: "another domain", f: file{domain: &latchkeyv1.Domain{Name: "alchemy"}}, want: `the domain option names "alchemy", not "filament"`},
		{name: "no name", f: file{domain: &latchkeyv1.Domain{DisplayName: "Filament"}}, want: `the domain option names "", not "filament"`},
		{name: "blank edge", f: file{domain: named(" Filament", "")}, want: `domain display name " Filament"`},
		{name: "http logo", f: file{domain: named("", "http://cdn.example.com/f.svg")}, want: "domain logo is not"},
		{name: "unknown field", f: file{domain: withUnknownField(named("Filament", ""))}, want: "the domain option has fields this SDK does not know"},
		{name: "newer file option", f: file{raw: optionField(50006), domain: &latchkeyv1.Domain{Name: "alchemy"}}, want: "has Latchkey option 50006, which this SDK does not know"},
		{name: "kind display name", kind: "Thing\t", want: `kind filament.thing display name "Thing\t"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := scoped(kind("filament.thing", read, update))
			k.DisplayName = tc.kind
			_, err := NewRegistration("filament", "1.0.0", servicesIn(t, tc.f, thing(k)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if n := strings.Count(err.Error(), "; ") + 1; n != 1 {
				t.Errorf("%d problems, want 1: %v", n, err)
			}
		})
	}
}

func TestRegistrationRefusesFilesThatDisagree(t *testing.T) {
	a := servicesIn(t, file{name: "a", domain: named("Filament", "")}, thing(scoped(kind("filament.a", read, update))))
	b := servicesIn(t, file{name: "b", domain: named("Filament 2", "")}, svc{name: "T", kinds: []*latchkeyv1.Kind{scoped(kind("filament.b", read, update))}, methods: []rpc{{name: "M", requires: req(needs(update, "id"))}}})
	_, err := NewRegistration("filament", "1.0.0", append(a, b...))
	if err == nil || !strings.Contains(err.Error(), "TestRegistrationRefusesFilesThatDisagreeb.proto: the domain option differs from the one in test/v1/TestRegistrationRefusesFilesThatDisagreea.proto") {
		t.Fatalf("err = %v", err)
	}
}
