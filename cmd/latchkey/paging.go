package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
)

// pager is the --limit and --next flags every list shares.
type pager struct {
	limit int32
	next  string
}

func (p *pager) addFlags(cmd *cobra.Command, noun string) {
	cmd.Flags().Int32Var(&p.limit, "limit", 50, "Show at most `N` "+noun)
	cmd.Flags().StringVar(&p.next, "next", "", "Show the page after `CURSOR`")
}

// request is the page the flags ask for.
func (p *pager) request() (*latchkeyv1.PaginationRequest, error) {
	if p.limit < 1 {
		return nil, errors.New("--limit must be at least 1")
	}
	req := &latchkeyv1.PaginationRequest{PageSize: p.limit}
	if p.next != "" {
		req.Cursor = &p.next
	}
	return req, nil
}

// printPage writes a titled table of rows and, when more remain, the
// command that shows the next page.
func (a *cliApp) printPage(title string, columns []style.Column, rows [][]string, page *latchkeyv1.PaginationResponse, command string) error {
	if err := a.table(title, columns, rows); err != nil || page.GetNextCursor() == "" {
		return err
	}
	p := style.New(a.stdout)
	_, err := fmt.Fprintf(a.stdout, "\n%s Showing %d of %d. To display the next page, run %s\n",
		p.Accent(">"), len(rows), page.GetTotal(), p.Bold("`"+command+" --next "+shellQuote(page.GetNextCursor())+"`"))
	return err
}

// nextCommand is the invocation that shows the page after this one: the
// command with its arguments and every flag it was given except --next.
func nextCommand(cmd *cobra.Command, args []string) string {
	parts := []string{cmd.CommandPath()}
	for _, arg := range args {
		parts = append(parts, shellQuote(arg))
	}
	cmd.Flags().Visit(func(f *pflag.Flag) {
		switch {
		case f.Name == "next":
		case f.Value.Type() == "bool" && f.Value.String() == "true":
			parts = append(parts, "--"+f.Name)
		case f.Value.Type() == "bool":
			parts = append(parts, "--"+f.Name+"=false")
		default:
			parts = append(parts, "--"+f.Name, shellQuote(f.Value.String()))
		}
	})
	return strings.Join(parts, " ")
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

// shellQuote quotes value for a POSIX shell when it needs quoting.
func shellQuote(value string) string {
	if shellSafe.MatchString(value) {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
