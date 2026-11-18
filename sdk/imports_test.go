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

// TestImportsStayLight checks every package the SDK pulls in. It reads the
// imports of every non-test file under sdk/ itself, whatever its build tags,
// so a file built only for embedded mode or another platform cannot slip
// one in, then asks go list for everything those imports depend on.
func TestImportsStayLight(t *testing.T) {
	imports := sourceImports(t)
	if len(imports) == 0 {
		t.Fatal("found no imports under sdk/")
	}
	args := append([]string{"list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "./..."}, imports...)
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
