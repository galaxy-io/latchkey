package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/galaxy-io/latchkey/datastore/export"
)

func (a *cliApp) exportCommand() *cobra.Command {
	var from, to string
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Move an embedded install's SQLite file into a Postgres service",
		Long: "Copy every tenant, kind and audit entry from an embedded install's latchkey.db into a " +
			"Postgres database that has Latchkey's roles and schema and is migrated. Stop the product first.",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{needsNoContext: ""},
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, ok := strings.CutPrefix(from, "sqlite:")
			if !ok || path == "" {
				return errors.New("--from must be sqlite:<path>")
			}
			res, err := export.Copy(cmd.Context(), path, to)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(a.stdout, "exported %d tenants\n", len(res.Tenants))
			if err == nil && len(res.Tenants) > 0 {
				_, err = fmt.Fprintf(a.stdout, "  %s\n", strings.Join(res.Tenants, ", "))
			}
			for _, table := range slices.Sorted(maps.Keys(res.Rows)) {
				if err == nil {
					_, err = fmt.Fprintf(a.stdout, "  %-18s %d rows\n", table, res.Rows[table])
				}
			}
			return err
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "Read the embedded install at `sqlite:PATH`")
	cmd.Flags().StringVar(&to, "to", "", "Write into the Postgres database at `DSN`, as latchkey_app (password from PGPASSWORD)")
	_ = cmd.MarkFlagRequired("from")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}
