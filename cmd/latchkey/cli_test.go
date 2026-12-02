package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestHelpListsExport(t *testing.T) {
	var out bytes.Buffer
	app := cliApp{stdout: &out, stderr: &out}
	if err := app.run(context.Background(), []string{"--help"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "export") {
		t.Errorf("help does not list export:\n%s", out.String())
	}
}

// Help shows a command's examples and aliases.
func TestHelpShowsExamplesAndAliases(t *testing.T) {
	for args, want := range map[string]string{
		"explain --help": "latchkey explain user:alice filament.pipeline update p1",
		"context --help": "context, ctx",
	} {
		var out bytes.Buffer
		app := cliApp{stdout: &out, stderr: &out}
		if err := app.run(context.Background(), strings.Fields(args)); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), want) {
			t.Errorf("latchkey %s missing %q:\n%s", args, want, out.String())
		}
	}
}

// export refuses what it cannot read before it touches either database.
func TestExportRefusesBadArguments(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "latchkey.db")
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no source":            {[]string{"export", "--to", "postgres://x"}, `"from" not set`},
		"no target":            {[]string{"export", "--from", "sqlite:" + missing}, `"to" not set`},
		"not a sqlite source":  {[]string{"export", "--from", "postgres://x", "--to", "postgres://y"}, "--from must be sqlite:<path>"},
		"an empty sqlite path": {[]string{"export", "--from", "sqlite:", "--to", "postgres://y"}, "--from must be sqlite:<path>"},
		"a missing file":       {[]string{"export", "--from", "sqlite:" + missing, "--to", "postgres://y"}, "no such file"},
		"an extra argument":    {[]string{"export", "--from", "sqlite:" + missing, "--to", "postgres://y", "extra"}, "unknown command"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			app := cliApp{stdout: &out, stderr: &out}
			err := app.run(context.Background(), tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

// With no home directory to keep contexts in, the commands that work on a
// database still run, and the rest say why they cannot.
func TestNoContextPath(t *testing.T) {
	noHome := errors.New("resolve home directory: $HOME is not defined")
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"export":      {[]string{"export", "--from", "postgres://x", "--to", "postgres://y"}, "--from must be sqlite:<path>"},
		"audit prune": {[]string{"audit", "prune", "--db", "mysql://db", "--older-than", "24h"}, "--db must be"},
		"audit":       {[]string{"audit"}, "resolve home directory"},
		"contexts":    {[]string{"context", "list"}, "resolve home directory"},
		"login":       {[]string{"auth", "login", "--server", "http://localhost:1"}, "resolve home directory"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			app := cliApp{stdout: &out, stderr: &out, contextPathErr: noHome}
			wantErr(t, app.run(t.Context(), tc.args), tc.want)
		})
	}
	// Help, shell completion and the version need no context either.
	for _, args := range [][]string{{"help", "export"}, {"completion", "bash"}, {"__complete", "ex"}, {"version"}, {"--version"}} {
		var out bytes.Buffer
		app := cliApp{stdout: &out, stderr: &out, contextPathErr: noHome}
		if err := app.run(t.Context(), args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
}
