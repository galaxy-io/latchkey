package sdk

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// allowedImports is everything outside the standard library the SDK may
// depend on, as import paths and the packages under them. Products take on whatever the SDK
// imports, and this list keeps that small so sdk/ can later become its own
// module without changing its import path. Change it deliberately.
var allowedImports = []string{
	"github.com/galaxy-io/latchkey/api",
	"github.com/galaxy-io/latchkey/sdk",
	"connectrpc.com/connect",
	"google.golang.org/protobuf",
	"golang.org/x/sync",
}

// TestImportsStayLight checks every package the SDK pulls in, in two steps.
// Every non-test file under sdk/ is read whatever its build tags, so a file
// built only for embedded mode or another platform cannot slip in a direct
// import. The go command says which are standard library for any platform,
// so syscall/js passes on Linux, and a module path without a dot or cgo's
// "C" does not. Then go list resolves what the allowed imports depend on.
func TestImportsStayLight(t *testing.T) {
	imports := sourceImports(t)
	if len(imports) == 0 {
		t.Fatal("found no imports under sdk/")
	}
	std := standard(t, imports)
	args := []string{"list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "./..."}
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
	for _, dep := range strings.Fields(string(out)) {
		if !allowed(dep) {
			t.Errorf("the SDK depends on %s, which is not in allowedImports", dep)
		}
	}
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
		path, isStd, _ := strings.Cut(line, " ")
		std[path] = isStd == "true"
	}
	return std
}

// sourceImports parses every non-test Go file under the current directory,
// ignoring build constraints.
func sourceImports(t *testing.T) []string {
	t.Helper()
	var imports []string
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range f.Imports {
			p, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			imports = append(imports, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(imports)
	return slices.Compact(imports)
}

func allowed(dep string) bool {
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
	} {
		if got := allowed(dep); got != want {
			t.Errorf("allowed(%q) = %v, want %v", dep, got, want)
		}
	}
}
