package main

import "github.com/spf13/cobra"

func init() {
	cobra.EnableCommandSorting = false
}

func (a *cliApp) rootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "latchkey",
		Long:          "Latchkey runs operator tasks against a Latchkey install.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(a.stdout)
	root.SetErr(a.statusWriter())
	root.AddCommand(
		a.exportCommand(),
	)
	return root
}
