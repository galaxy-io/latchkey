package latchkey_test

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The SDK is this module's root package, and products take on whatever it
// imports. These tests keep that small, and keep the dependency pointing one
// way: the SDK never imports the engine, datastore or server, so they may
// import it, as embedded mode does, without an import cycle.

// module is this module's path.
const module = "github.com/galaxy-io/latchkey"

// sdkPackages are the directories, relative to the module root, of the
// packages every product imports, whatever its mode. Each is checked on its
// own, never its subdirectories, since the root holds the whole module.
var sdkPackages = []string{"."}

// otherPackages are the module's top-level directories that are not the
// SDK. Every package in the module is under one of these or in sdkPackages,
// so a new SDK package cannot be left out of the checks. embedded and
// latchkeytest run Latchkey itself, so only a product that embeds it, or
// tests against it, takes on what they import. cmd is a module of its own,
// which nothing here can import.
var otherPackages = []string{"api", "datastore", "embedded", "engine", "examples", "identity", "latchkeytest", "server", "snapshot", "ui", "version"}

// allowedImports is everything outside the standard library the SDK may
// depend on, as import paths and the packages under them. Change it
// deliberately.
var allowedImports = []string{
	module + "/api",
	"connectrpc.com/connect",
	"google.golang.org/protobuf",
	"golang.org/x/mod/semver",
	"golang.org/x/sync",
	// The OpenTelemetry API, for the SDK's spans and metrics, and what it
	// depends on.
	"go.opentelemetry.io/otel",
	"go.opentelemetry.io/auto/sdk",
	"github.com/go-logr/logr",
	"github.com/go-logr/stdr",
	"github.com/cespare/xxhash/v2",
}

// TestImportsStayLight checks every package the SDK pulls in, in three
// steps. Every file of each SDK package is read whatever its build tags, so
// a file built only for embedded mode or another platform cannot slip in an
// import. The go command says which imports are standard library for any
// platform, so syscall/js passes on Linux, and a module path without a dot or
// cgo's "C" does not. Then go list resolves what the SDK and its allowed
// imports depend on. Last, every file of the module's own packages among
// those, such as api/, is read whatever its build tags too.
func TestImportsStayLight(t *testing.T) {
	var sdkDirs []string
	for _, dir := range sdkPackages {
		sdkDirs = append(sdkDirs, "./"+dir)
	}
	imports := packageImports(t, sdkDirs...)
	if len(imports) == 0 {
		t.Fatal("found no imports in the SDK packages")
	}
	std := standard(t, imports)
	args := append([]string{"list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}"}, sdkDirs...)
	for _, imp := range imports {
		switch {
		case std[imp]:
		case !allowed(imp):
			t.Errorf("the SDK imports %s, which is not in allowedImports", imp)
		default:
			args = append(args, imp)
		}
	}
	out, err := exec.Command("go", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	var ours []string
	for _, dep := range strings.Fields(string(out)) {
		switch {
		case !allowed(dep):
			t.Errorf("the SDK depends on %s, which is not in allowedImports", dep)
		case strings.HasPrefix(dep, module+"/") && !isSDK(dep):
			ours = append(ours, dep)
		}
	}
	if len(ours) == 0 {
		return
	}
	theirs := packageImports(t, ours...)
	std = standard(t, theirs)
	for _, imp := range theirs {
		if !std[imp] && !allowed(imp) {
			t.Errorf("a package the SDK depends on imports %s, which is not in allowedImports", imp)
		}
	}
}

// TestEveryPackageIsClassified fails on a package that is neither in
// sdkPackages nor under otherPackages, such as a new SDK package nobody
// listed, which TestImportsStayLight would otherwise never check.
func TestEveryPackageIsClassified(t *testing.T) {
	out, err := exec.Command("go", "list", "./...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if isSDK(pkg) {
			continue
		}
		top, _, _ := strings.Cut(strings.TrimPrefix(pkg, module+"/"), "/")
		if !slices.Contains(otherPackages, top) {
			t.Errorf("package %s is in neither sdkPackages nor otherPackages", pkg)
		}
	}
}

// packageImports reads the imports of every non-test file in the given
// packages whatever its build tags, skipping files of another package, such
// as a //go:build ignore program next to the SDK.
func packageImports(t *testing.T, pkgs ...string) []string {
	t.Helper()
	args := append([]string{"list", "-e", "-f", "{{.Dir}} {{.Name}}"}, pkgs...)
	out, err := exec.Command("go", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	var imports []string
	fset := token.NewFileSet()
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		dir, name, _ := strings.Cut(line, " ")
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			file := e.Name()
			if e.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, filepath.Join(dir, file), nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			if f.Name.Name != name {
				continue
			}
			for _, spec := range f.Imports {
				p, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					t.Fatal(err)
				}
				imports = append(imports, p)
			}
		}
	}
	slices.Sort(imports)
	return slices.Compact(imports)
}

// standard reports which import paths are in the standard library, as the
// go command knows it for every platform, so syscall/js counts on Linux too.
// A module path without a dot, or cgo's "C", is not standard.
func standard(t *testing.T, paths []string) map[string]bool {
	t.Helper()
	args := append([]string{"list", "-e", "-f", "{{.ImportPath}} {{.Standard}}"}, paths...)
	out, err := exec.Command("go", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	std := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		p, isStd, _ := strings.Cut(line, " ")
		std[p] = isStd == "true"
	}
	return std
}

// isSDK reports whether pkg is one of the SDK packages.
func isSDK(pkg string) bool {
	for _, dir := range sdkPackages {
		if pkg == path.Join(module, dir) {
			return true
		}
	}
	return false
}

// allowed reports whether the SDK may depend on dep: an SDK package, or an
// allowed import or a package under one.
func allowed(dep string) bool {
	if isSDK(dep) {
		return true
	}
	for _, prefix := range allowedImports {
		if dep == prefix || strings.HasPrefix(dep, prefix+"/") {
			return true
		}
	}
	return false
}

func TestStandard(t *testing.T) {
	got := standard(t, []string{"fmt", "syscall/js", "C", "example/foo", "connectrpc.com/connect", "github.com/galaxy-io/latchkey/engine"})
	for path, want := range map[string]bool{
		"fmt": true, "syscall/js": true,
		"C": false, "example/foo": false, "connectrpc.com/connect": false, "github.com/galaxy-io/latchkey/engine": false,
	} {
		if got[path] != want {
			t.Errorf("standard %q = %v, want %v", path, got[path], want)
		}
	}
}

func TestAllowedMatchesWholePaths(t *testing.T) {
	for dep, want := range map[string]bool{
		"connectrpc.com/connect":                     true,
		"connectrpc.com/connect/internal/x":          true,
		"connectrpc.com/connect-evil":                false,
		"github.com/galaxy-io/latchkey/api/latchkey": true,
		"github.com/galaxy-io/latchkey/apiserver":    false,
		"github.com/galaxy-io/latchkey/engine":       false,
		"github.com/galaxy-io/latchkey":              true,
		"github.com/galaxy-io/latchkey/server":       false,
		"github.com/galaxy-io/latchkey-evil":         false,
		"golang.org/x/mod/semver":                    true,
		"golang.org/x/mod/modfile":                   false,
	} {
		if got := allowed(dep); got != want {
			t.Errorf("allowed(%q) = %v, want %v", dep, got, want)
		}
	}
}
