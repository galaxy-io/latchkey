package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/galaxy-io/latchkey/cmd/internal/cli/contexts"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
)

type cliApp struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	// contextPath is contexts.yaml. credentials.yaml sits beside it.
	contextPath string
	// contextName is --context, empty for the current context.
	contextName string
	layout      style.Layout
}

func (a *cliApp) run(ctx context.Context, args []string) error {
	layout, err := style.ParseLayout(os.Getenv("LATCHKEY_LAYOUT"))
	if err != nil {
		return fmt.Errorf("LATCHKEY_LAYOUT: %w", err)
	}
	a.layout = layout
	root := a.rootCommand()
	root.SetArgs(args)
	return root.ExecuteContext(ctx)
}

func (a *cliApp) contextRegistry() *contexts.Registry {
	return contexts.NewRegistry(contexts.Store{Path: a.contextPath})
}

// table writes a titled table in the selected layout.
func (a *cliApp) table(title string, columns []style.Column, rows [][]string) error {
	p := style.New(a.stdout)
	_, err := fmt.Fprintf(a.stdout, "%s\n\n%s", title, p.Grid(a.layout, columns, rows))
	return err
}

func printSuccess(w io.Writer, message string) error {
	_, err := fmt.Fprintln(w, message+".")
	return err
}

func (a *cliApp) statusWriter() io.Writer {
	if a.stderr != nil {
		return a.stderr
	}
	return a.stdout
}

func (a *cliApp) input() io.Reader {
	if a.stdin != nil {
		return a.stdin
	}
	return os.Stdin
}

// confirm asks a yes/no question on the status writer and reads one line of
// stdin. Empty input on a closed stdin is an error, not a refusal, so scripts
// learn to pass --force rather than silently no-op.
func (a *cliApp) confirm(question string) (bool, error) {
	out := a.statusWriter()
	if _, err := fmt.Fprintf(out, "%s [y/N] ", question); err != nil {
		return false, err
	}
	answer, err := bufio.NewReader(a.input()).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read confirmation: %w", err)
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	if errors.Is(err, io.EOF) && answer == "" {
		return false, errors.New("confirmation requires input, so rerun with --force to bypass")
	}
	if answer == "y" || answer == "yes" {
		return true, nil
	}
	_, err = fmt.Fprintln(out, "Cancelled.")
	return false, err
}

// dash shows an empty cell as a dash.
func dash(text string) string {
	if text == "" {
		return "–"
	}
	return text
}
