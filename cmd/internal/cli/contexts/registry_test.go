package contexts

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testRegistry(t *testing.T) (*Registry, Store) {
	t.Helper()
	store := Store{Path: filepath.Join(t.TempDir(), "latchkey", "contexts.yaml")}
	return NewRegistry(store), store
}

var prod = Target{Server: "https://latchkey.example.com", Tenant: "acme", AuthProfile: "prod"}

func TestEmptyRegistryHasNoContext(t *testing.T) {
	registry, _ := testRegistry(t)
	items, err := registry.List()
	if err != nil || len(items) != 0 {
		t.Fatalf("List = %v, %v, want none", items, err)
	}
	if _, err := registry.Resolve(""); !errors.Is(err, ErrNoContext) {
		t.Fatalf("Resolve = %v, want ErrNoContext", err)
	}
}

func TestSetAndUseRoundTrip(t *testing.T) {
	registry, store := testRegistry(t)
	if _, err := registry.SetAndUse("prod", prod); err != nil {
		t.Fatal(err)
	}
	got, err := registry.Resolve("")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "prod" || !got.Current || got.Target != prod {
		t.Fatalf("Resolve = %+v", got)
	}
	info, err := os.Stat(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("contexts file mode %o, want 600", perm)
	}
}

func TestSetKeepsTheSelection(t *testing.T) {
	registry, _ := testRegistry(t)
	if _, err := registry.SetAndUse("prod", prod); err != nil {
		t.Fatal(err)
	}
	if err := registry.Set("staging", Target{Server: "http://localhost:8080"}); err != nil {
		t.Fatal(err)
	}
	items, err := registry.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Name != "prod" || !items[0].Current || items[1].Current {
		t.Fatalf("List = %+v, want prod current then staging", items)
	}
	if got, err := registry.Resolve("staging"); err != nil || got.Current {
		t.Fatalf("Resolve(staging) = %+v, %v, want it found and not current", got, err)
	}
}

func TestUse(t *testing.T) {
	registry, _ := testRegistry(t)
	if err := registry.Set("prod", prod); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Use("nope"); err == nil {
		t.Fatal("Use of an unknown context succeeded")
	}
	if _, err := registry.Use("prod"); err != nil {
		t.Fatal(err)
	}
	if got, err := registry.Resolve(""); err != nil || got.Name != "prod" {
		t.Fatalf("Resolve = %+v, %v", got, err)
	}
}

func TestRenameCarriesTheSelection(t *testing.T) {
	registry, _ := testRegistry(t)
	if _, err := registry.SetAndUse("prod", prod); err != nil {
		t.Fatal(err)
	}
	if err := registry.Set("other", prod); err != nil {
		t.Fatal(err)
	}
	if err := registry.Rename("prod", "other"); err == nil {
		t.Fatal("Rename onto an existing context succeeded")
	}
	if err := registry.Rename("nope", "x"); err == nil {
		t.Fatal("Rename of an unknown context succeeded")
	}
	if err := registry.Rename("prod", "production"); err != nil {
		t.Fatal(err)
	}
	if got, err := registry.Resolve(""); err != nil || got.Name != "production" {
		t.Fatalf("Resolve = %+v, %v, want production current", got, err)
	}
	if _, err := registry.Resolve("prod"); err == nil {
		t.Fatal("the old name still resolves")
	}
}

func TestDeleteRefusesTheCurrentContext(t *testing.T) {
	registry, _ := testRegistry(t)
	if _, err := registry.SetAndUse("prod", prod); err != nil {
		t.Fatal(err)
	}
	if err := registry.Set("staging", prod); err != nil {
		t.Fatal(err)
	}
	if err := registry.Delete("prod"); err == nil {
		t.Fatal("deleted the current context")
	}
	if err := registry.Delete("nope"); err == nil {
		t.Fatal("deleted an unknown context")
	}
	if err := registry.Delete("staging"); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Resolve("staging"); err == nil {
		t.Fatal("staging still resolves")
	}
}

func TestValidate(t *testing.T) {
	registry, _ := testRegistry(t)
	for name, tc := range map[string]struct {
		name   string
		target Target
	}{
		"a bad name":        {"-prod", prod},
		"no server":         {"prod", Target{}},
		"a relative server": {"prod", Target{Server: "latchkey.example.com"}},
		"another scheme":    {"prod", Target{Server: "ftp://latchkey.example.com"}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := registry.Set(tc.name, tc.target); err == nil {
				t.Fatalf("Set(%q, %+v) succeeded", tc.name, tc.target)
			}
		})
	}
}

// A file naming a field the registry does not know is refused rather than
// rewritten without it.
func TestLoadRefusesUnknownFields(t *testing.T) {
	registry, store := testRegistry(t)
	if err := os.MkdirAll(filepath.Dir(store.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	doc := "current: prod\ncontexts:\n  prod:\n    server: https://x.example.com\n    token: secret\n"
	if err := os.WriteFile(store.Path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.List(); err == nil {
		t.Fatal("loaded a file with an unknown field")
	}

	// So is a second document, which the next write would drop.
	doc = "current: \"\"\ncontexts: {}\n---\nfuture_setting: keep\n"
	if err := os.WriteFile(store.Path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.List(); err == nil {
		t.Fatal("loaded a file with two documents")
	}
	// A trailing separator holds no second document.
	if err := os.WriteFile(store.Path, []byte("current: \"\"\ncontexts: {}\n---\n# end\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.List(); err != nil {
		t.Fatalf("a trailing separator was refused: %v", err)
	}
}
