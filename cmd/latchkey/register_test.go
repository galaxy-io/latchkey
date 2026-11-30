package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/api/latchkey/v1/latchkeyv1connect"
)

var (
	readUpdate = []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ, latchkeyv1.Action_ACTION_UPDATE}
	readOnly   = []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ}
)

// writeFile writes msg as protobuf JSON and returns its path.
func writeFile(t *testing.T, name string, msg proto.Message) string {
	t.Helper()
	data, err := protojson.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func (l latchkey) kinds(t *testing.T) []string {
	t.Helper()
	req := connect.NewRequest(&latchkeyv1.ListKindsRequest{})
	req.Header().Set("Authorization", "Bearer ops")
	resp, err := latchkeyv1connect.NewDomainServiceClient(http.DefaultClient, l.url).ListKinds(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, k := range resp.Msg.GetKinds() {
		names = append(names, k.GetName())
	}
	return names
}

// row is the line of out about name, its columns joined by one space.
func row(out, name string) string {
	for line := range strings.Lines(out) {
		if fields := strings.Fields(line); len(fields) > 1 && fields[1] == name {
			return strings.Join(fields, " ")
		}
	}
	return ""
}

func TestRegister(t *testing.T) {
	l := serve(t)
	l.login(t, "filament", "filament", "")
	v1 := writeFile(t, "v1.json", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.9.0", Kinds: []*latchkeyv1.Kind{
		{Name: "filament.pipeline", Actions: readUpdate, ResourceScoped: true},
		{Name: "filament.legacy", Actions: readOnly},
		{Name: "filament.kept", Actions: readOnly},
	}})

	out := l.must(t, "--layout", "plain", "register", "-f", v1, "--dry-run")
	wantIn(t, "dry run", out, "Dry run of filament v1.9.0", "would change filament", "Nothing was written")
	if got := row(out, "filament.pipeline"); got != "+ filament.pipeline new, read update, resource scoped true" {
		t.Fatalf("a new kind's row = %q", got)
	}
	if got := row(out, "filament.legacy"); got != "+ filament.legacy new, read" {
		t.Fatalf("a new kind with nothing set has the row %q", got)
	}
	if got := l.kinds(t); len(got) != 0 {
		t.Fatalf("a dry run registered %v", got)
	}
	out, status, err := l.run(t, "", "register", "-f", v1)
	if err != nil {
		t.Fatal(err)
	}
	wantIn(t, "push", out, "Changes to filament v1.9.0", "+ filament.pipeline")
	wantIn(t, "push", status, "Registered filament v1.9.0 at instance revision")
	if got := l.kinds(t); len(got) != 3 {
		t.Fatalf("kinds after the push = %v", got)
	}
	wantIn(t, "unchanged", l.done(t, "register", "-f", v1), "filament v1.9.0 changed nothing.")

	// The next build names the domain, adds a kind, adds an action and
	// retires one on another, and retires a kind. A push only adds, so
	// update and the kind it leaves out both stay and are not listed.
	v2 := writeFile(t, "v2.json", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.10.0", DisplayName: "Filament", Kinds: []*latchkeyv1.Kind{
		{Name: "filament.pipeline", Actions: []latchkeyv1.Action{latchkeyv1.Action_ACTION_READ, latchkeyv1.Action_ACTION_INVOKE}, ResourceScoped: true},
		{Name: "filament.connection", Actions: readOnly},
	}, RetiredKinds: []string{"filament.legacy"}, RetiredActions: map[string]*latchkeyv1.ActionList{
		"filament.pipeline": {Actions: []latchkeyv1.Action{latchkeyv1.Action_ACTION_UPDATE, latchkeyv1.Action_ACTION_DELETE}},
	}})
	out = l.must(t, "--layout", "plain", "register", "-f", v2, "--dry-run")
	for name, want := range map[string]string{
		"filament.connection": "+ filament.connection new, read",
		"filament.pipeline":   "~ filament.pipeline adds invoke, retires update",
		"filament.legacy":     "- filament.legacy retired",
		"filament":            `~ filament display name "Filament"`,
	} {
		if got := row(out, name); got != want {
			t.Errorf("the row of %s = %q, want %q", name, got, want)
		}
	}
	if strings.Contains(out, "filament.kept") || strings.Count(out, "filament.pipeline") != 1 {
		t.Fatalf("dry run lists a kind the push leaves alone, or pipeline twice:\n%s", out)
	}
	l.done(t, "register", "-f", v2)
	// The same push again, retired kind and action included, changes nothing.
	wantIn(t, "again", l.must(t, "register", "-f", v2, "--dry-run"), "would change nothing. The newest version would be v1.10.0.")

	// Every other field of a kind is listed with its new value.
	v3 := writeFile(t, "v3.json", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.11", Kinds: []*latchkeyv1.Kind{
		{Name: "filament.pipeline", Actions: readOnly},
		{Name: "filament.connection", Actions: readOnly, AdminOnly: true, ParentKind: "filament.pipeline", DisplayName: "Connection"},
	}})
	out = l.must(t, "--layout", "plain", "register", "-f", v3, "--dry-run")
	wantIn(t, "fields", out, "Dry run of filament v1.11.0")
	if got := row(out, "filament.pipeline"); got != "~ filament.pipeline resource scoped false" {
		t.Errorf("unscoping = %q", got)
	}
	if got := row(out, "filament.connection"); got != `~ filament.connection admin only true, display name "Connection", parent kind "filament.pipeline"` {
		t.Errorf("a kind's fields = %q", got)
	}
	l.done(t, "register", "-f", v3)
	// So is a field the push takes away, and a retired kind that changes
	// stays a change.
	v4 := writeFile(t, "v4.json", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.12.0", Kinds: []*latchkeyv1.Kind{
		{Name: "filament.connection", Actions: readOnly, AdminOnly: true},
		{Name: "filament.legacy", Actions: readUpdate},
	}})
	out = l.must(t, "--layout", "plain", "register", "-f", v4, "--dry-run")
	if got := row(out, "filament.connection"); got != "~ filament.connection parent kind none" {
		t.Errorf("a removed parent = %q", got)
	}
	if got := row(out, "filament.legacy"); got != "~ filament.legacy adds update" {
		t.Errorf("a change to a retired kind = %q", got)
	}

	// An older build changes nothing, and both say why. 1.9.0 is older
	// than 1.11.0 as a version, though not as text.
	wantIn(t, "older dry run", l.must(t, "register", "-f", v1, "--dry-run"), "would change nothing, as it is older than the newest version, v1.11.0")
	wantIn(t, "older push", l.done(t, "register", "-f", v1), "filament v1.9.0 changed nothing, as the newest version is v1.11.0")
}

// The version is shown as the server stores it, so a short one or one with
// build metadata is never mistaken for an older push.
func TestRegisterVersions(t *testing.T) {
	l := serve(t)
	l.login(t, "filament", "filament", "")
	kinds := []*latchkeyv1.Kind{{Name: "filament.pipeline", Actions: readOnly}}
	short := writeFile(t, "short.json", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.3", Kinds: kinds})
	wantIn(t, "short", l.done(t, "register", "-f", short), "Registered filament v1.3.0 at")
	build := writeFile(t, "build.json", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "v1.3.0+abc123", Kinds: kinds})
	for _, args := range [][]string{{"register", "-f", build}, {"register", "-f", build, "--dry-run"}, {"register", "-f", short}} {
		out, status, err := l.run(t, "", args...)
		if err != nil {
			t.Fatal(err)
		}
		got := out + status
		if !strings.Contains(got, "change nothing.") && !strings.Contains(got, "changed nothing.") || strings.Contains(got, "older") {
			t.Fatalf("%v = %q, want a plain no-op that blames no newer version", args, got)
		}
	}
}

// Only --dry-run makes a dry run: a manifest cannot turn a push into one, or
// a dry run into a push.
func TestRegisterDryRunIsTheFlag(t *testing.T) {
	l := serve(t)
	l.login(t, "filament", "filament", "")
	kinds := []*latchkeyv1.Kind{{Name: "filament.pipeline", Actions: readOnly}}
	dry := writeFile(t, "dry.json", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: kinds, ValidateOnly: true})
	wantIn(t, "push", l.done(t, "register", "-f", dry), "Registered filament v1.0.0 at instance revision 2")
	if got := l.kinds(t); len(got) != 1 {
		t.Fatalf("a push of a validate_only manifest registered %v", got)
	}
}

func TestRegisterRefusals(t *testing.T) {
	l := serve(t)
	l.login(t, "filament", "filament", "")
	other := writeFile(t, "other.json", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0", Kinds: []*latchkeyv1.Kind{
		{Name: "alchemy.flow", Actions: readOnly},
	}})
	_, _, err := l.run(t, "", "register", "-f", other, "--dry-run")
	wantErr(t, err, "invalid_argument", "alchemy.flow")

	missing := filepath.Join(t.TempDir(), "nope.json")
	_, _, err = l.run(t, "", "register", "-f", missing)
	wantErr(t, err, "nope.json")
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{"domain":"filament","kindz":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = l.run(t, "", "register", "-f", bad)
	wantErr(t, err, "bad.json", "kindz")
	_, _, err = l.run(t, "", "register")
	wantErr(t, err, `"file" not set`)
	_, _, err = l.run(t, "", "register", "-f", bad, "extra")
	wantErr(t, err, "extra")

	// Only the domain's owner may register it, dry run or not.
	l.login(t, "ops", "ops", "")
	ok := writeFile(t, "ok.json", &latchkeyv1.RegisterDomainRequest{Domain: "filament", Version: "1.0.0"})
	_, _, err = l.run(t, "", "register", "-f", ok, "--dry-run")
	wantErr(t, err, "permission_denied")
}
