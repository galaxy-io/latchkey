package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
)

// prune runs audit prune with no context or login, as an operator's job
// does, answering its question with stdin.
func prune(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	var out, status bytes.Buffer
	app := cliApp{stdin: strings.NewReader(stdin), stdout: &out, stderr: &status, contextPath: filepath.Join(t.TempDir(), "contexts.yaml")}
	err := app.run(t.Context(), append([]string{"audit", "prune"}, args...))
	return out.String() + status.String(), err
}

func TestAuditPrune(t *testing.T) {
	path := filepath.Join(t.TempDir(), "latchkey.db")
	store, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Making a tenant audits its first entries.
	if _, _, err := store.EnsureTenant(t.Context(), "acme", nil, datastore.Actor{ID: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db := "sqlite:" + path
	missing := filepath.Join(t.TempDir(), "nope.db")
	time.Sleep(5 * time.Millisecond)

	out, err := prune(t, "", "--db", db, "--older-than", "24h", "--force")
	if err != nil {
		t.Fatal(err)
	}
	wantIn(t, "nothing old", out, "Pruned 0 audit entries from before ")
	// A time works as a duration does.
	out, err = prune(t, "", "--db", db, "--older-than", "2026-01-01T00:00:00Z", "--force")
	if err != nil {
		t.Fatal(err)
	}
	wantIn(t, "a time", out, "Pruned 0 audit entries from before 2026-01-01T00:00:00Z.")

	// It asks first, and an answer other than yes prunes nothing.
	out, err = prune(t, "n\n", "--db", db, "--older-than", "1ms")
	if err != nil {
		t.Fatal(err)
	}
	wantIn(t, "declined", out, "Remove the audit entries from before ", "Cancelled.")
	if _, err := prune(t, "", "--db", db, "--older-than", "1ms"); err == nil {
		t.Fatal("pruned with nobody to ask and no --force")
	}
	out, err = prune(t, "y\n", "--db", db, "--older-than", "1ms")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Pruned 0 ") || !strings.Contains(out, " audit entries from before ") {
		t.Fatalf("pruning everything older than a millisecond = %q, want entries pruned, so the declined runs pruned none", out)
	}

	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no database":       {[]string{"--older-than", "24h"}, `"db" not set`},
		"no cutoff":         {[]string{"--db", db}, `"older-than" not set`},
		"another database":  {[]string{"--db", "mysql://db", "--older-than", "24h"}, "--db must be"},
		"an empty database": {[]string{"--db", "", "--older-than", "24h"}, "--db is empty"},
		"a blank database":  {[]string{"--db", " \t", "--older-than", "24h"}, "--db is empty"},
		"a missing file":    {[]string{"--db", "sqlite:" + missing, "--older-than", "24h"}, "nope.db"},
		"not a time":        {[]string{"--db", db, "--older-than", "yesterday"}, "--older-than must be"},
		"a future time":     {[]string{"--db", db, "--older-than", "2999-01-01T00:00:00Z"}, "in the future"},
		"a duration ahead":  {[]string{"--db", db, "--older-than", "-24h"}, "in the future"},
		"an extra argument": {[]string{"--db", db, "--older-than", "24h", "extra"}, "extra"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := prune(t, "", append(c.args, "--force")...)
			wantErr(t, err, c.want)
		})
	}
	// A missing file is not created.
	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("pruning a missing file left %v", err)
	}
}
