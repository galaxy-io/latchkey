package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/galaxy-io/latchkey/version"
)

func (a *cliApp) versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:         "version",
		Short:       "Print the version",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{needsNoContext: ""},
		RunE: func(*cobra.Command, []string) error {
			_, err := fmt.Fprintf(a.stdout, "latchkey %s\n", version.String())
			return err
		},
	}
}
