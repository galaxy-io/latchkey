package main

import (
	"fmt"
	"os"
	"strings"
	"text/template"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
	"github.com/galaxy-io/latchkey/version"
)

func init() {
	cobra.EnableCommandSorting = false
}

// needsNoContext annotates a command that calls no server, such as one
// that works on a database itself, so it runs without contexts.yaml.
const needsNoContext = "needs-no-context"

// needsContext reports whether cmd reads contexts.yaml. Commands marked
// needsNoContext do not, nor do cobra's own help and completion commands.
func needsContext(cmd *cobra.Command) bool {
	if _, ok := cmd.Annotations[needsNoContext]; ok {
		return false
	}
	switch cmd.Name() {
	case "help", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
		return false
	}
	return cmd.Parent() == nil || cmd.Parent().Name() != "completion"
}

func (a *cliApp) rootCommand() *cobra.Command {
	var layout string
	root := &cobra.Command{
		Use:           "latchkey",
		Long:          "Latchkey manages a Latchkey server's tenants and access, and runs operator tasks.",
		Version:       version.String(),
		SilenceUsage:  true,
		SilenceErrors: true,
		// --layout wins over LATCHKEY_LAYOUT, so only the one in effect is
		// parsed.
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if a.contextPathErr != nil && needsContext(cmd) {
				return a.contextPathErr
			}
			value, source := os.Getenv("LATCHKEY_LAYOUT"), "LATCHKEY_LAYOUT"
			if cmd.Flags().Changed("layout") {
				value, source = layout, "--layout"
			}
			parsed, err := style.ParseLayout(value)
			if err != nil {
				return fmt.Errorf("%s: %w", source, err)
			}
			a.layout = parsed
			return nil
		},
	}
	root.SetVersionTemplate("latchkey {{.Version}}\n")
	root.SetIn(a.input())
	root.SetOut(a.stdout)
	root.SetErr(a.statusWriter())
	root.PersistentFlags().StringVar(&a.contextName, "context", "", "Run against context `NAME`")
	root.PersistentFlags().StringVar(&layout, "layout", "boxed", "Draw tables as `boxed` or plain (also LATCHKEY_LAYOUT)")

	a.installHelpStyle(root)
	root.AddCommand(
		a.membersCommand(),
		a.groupsCommand(),
		a.bindingsCommand(),
		a.rolesCommand(),
		a.explainCommand(),
		a.auditCommand(),
		a.registerCommand(),
		a.tenantsCommand(),
		a.exportCommand(),
		a.contextCommand(),
		a.authCommand(),
		a.versionCommand(),
	)
	return root
}

const usageTemplate = `{{heading "Usage:"}}{{if and .Runnable (not .HasAvailableSubCommands)}}
  {{useLine .}}{{end}}{{if .HasAvailableSubCommands}}
  {{literal .CommandPath}} {{muted "[command]"}}{{end}}{{if gt (len .Aliases) 0}}

{{heading "Aliases:"}}
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

{{heading "Examples:"}}
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}

{{heading "Available Commands:"}}{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{literal (rpad .Name .NamePadding)}} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

{{heading "Flags:"}}
{{flagUsages .LocalFlags}}{{end}}{{if .HasAvailableInheritedFlags}}

{{heading "Global Flags:"}}
{{flagUsages .InheritedFlags}}{{end}}{{if .HasAvailableSubCommands}}

{{muted (printf "Use \"%s [command] --help\" for more information about a command." .CommandPath)}}{{end}}
`

// installHelpStyle colours cobra's help as Filament's CLI does: headings,
// literals, placeholders. The template is private to this root so parallel
// apps never share cobra's global func map.
func (a *cliApp) installHelpStyle(root *cobra.Command) {
	p := style.New(a.stdout)
	funcs := template.FuncMap{
		"heading": p.Bold,
		"literal": p.Accent,
		"muted":   p.Muted,
		"rpad":    func(text string, width int) string { return fmt.Sprintf("%-*s", width, text) },
		"useLine": func(cmd *cobra.Command) string {
			path := cmd.CommandPath()
			return p.Accent(path) + p.Muted(strings.TrimPrefix(cmd.UseLine(), path))
		},
		"flagUsages": func(flags *pflag.FlagSet) string { return flagUsages(p, flags) },
	}
	usage := template.Must(template.New("usage").Funcs(funcs).Parse(usageTemplate))
	root.SetUsageFunc(func(cmd *cobra.Command) error {
		return usage.Execute(cmd.OutOrStdout(), cmd)
	})
}

func flagUsages(p style.Painter, flags *pflag.FlagSet) string {
	rows := []flagRow{}
	flags.VisitAll(func(flag *pflag.Flag) {
		if flag.Hidden {
			return
		}
		placeholder, usage := pflag.UnquoteUsage(flag)
		short, name := "    ", "--"+flag.Name
		if flag.Shorthand != "" {
			short = "-" + flag.Shorthand + ", "
		}
		plain, painted := short+name, short+p.Accent(name)
		if placeholder != "" {
			plain += " " + placeholder
			painted += " " + p.Muted(placeholder)
		}
		if flag.DefValue != "" && flag.DefValue != "false" && flag.DefValue != "0" && flag.DefValue != "0s" && flag.DefValue != "[]" {
			usage += " " + p.Muted("(default "+flag.DefValue+")")
		}
		rows = append(rows, flagRow{plain: plain, painted: painted, usage: usage})
	})
	return strings.TrimRight(alignFlagRows(rows), "\n")
}

// flagRow is one help line: the flag as plain text for measuring, as painted
// text for printing, and its usage.
type flagRow struct {
	plain, painted, usage string
}

// alignFlagRows indents rows and lines their usage up in one column.
func alignFlagRows(rows []flagRow) string {
	width := 0
	for _, row := range rows {
		width = max(width, len(row.plain))
	}
	var out strings.Builder
	for _, row := range rows {
		out.WriteString("  " + row.painted + strings.Repeat(" ", width-len(row.plain)) + "   " + row.usage + "\n")
	}
	return out.String()
}
