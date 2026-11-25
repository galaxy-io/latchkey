package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	cliauth "github.com/galaxy-io/latchkey/cmd/internal/cli/auth"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/contexts"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
)

func (a *cliApp) contextCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "context",
		Aliases: []string{"ctx"},
		Short:   "Manage contexts",
		Long: `Manage contexts.

A context names a Latchkey server and the tenant commands act on. Contexts
are stored apart from credentials. Use --context NAME to select a context
for one invocation.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 1 {
				return a.useContext(args[0])
			}
			return a.printCurrentContext()
		},
	}
	cmd.AddCommand(
		a.contextAddCommand(),
		&cobra.Command{
			Use:     "list",
			Aliases: []string{"ls"},
			Short:   "List contexts",
			Args:    cobra.NoArgs,
			RunE:    func(*cobra.Command, []string) error { return a.listContexts() },
		},
		&cobra.Command{
			Use:   "current",
			Short: "Print the current context",
			Args:  cobra.NoArgs,
			RunE:  func(*cobra.Command, []string) error { return a.printCurrentContext() },
		},
		&cobra.Command{
			Use:   "use <name>",
			Short: "Switch the current context",
			Args:  cobra.ExactArgs(1),
			RunE:  func(_ *cobra.Command, args []string) error { return a.useContext(args[0]) },
		},
		&cobra.Command{
			Use:   "rename <name> <new-name>",
			Short: "Rename a context",
			Args:  cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, args []string) error {
				if err := a.contextRegistry().Rename(args[0], args[1]); err != nil {
					return err
				}
				return printSuccess(a.statusWriter(), fmt.Sprintf("Renamed context %s to %s", args[0], args[1]))
			},
		},
		&cobra.Command{
			Use:   "delete <name>",
			Short: "Delete a context",
			Args:  cobra.ExactArgs(1),
			RunE:  func(_ *cobra.Command, args []string) error { return a.deleteContext(args[0]) },
		},
	)
	return cmd
}

func (a *cliApp) printCurrentContext() error {
	current, err := a.contextRegistry().Resolve(a.contextName)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(a.stdout, current.Name)
	return err
}

func (a *cliApp) useContext(name string) error {
	selected, err := a.contextRegistry().Use(name)
	if err != nil {
		return err
	}
	return printSuccess(a.statusWriter(), "Switched to context "+selected.Name)
}

// deleteContext removes a context and, when no other context shares them,
// its stored credentials.
func (a *cliApp) deleteContext(name string) error {
	registry := a.contextRegistry()
	target, err := registry.Resolve(name)
	if err != nil {
		return err
	}
	if err := registry.Delete(name); err != nil {
		return err
	}
	if err := a.removeUnusedProfile(registry, target.Target.AuthProfile); err != nil {
		return fmt.Errorf("deleted context %s, but %w", name, err)
	}
	return printSuccess(a.statusWriter(), "Deleted context "+name)
}

// removeUnusedProfile deletes stored credentials once no context references
// them. Call it after the referencing context is gone from the registry.
func (a *cliApp) removeUnusedProfile(registry *contexts.Registry, profile string) error {
	if profile == "" || a.profileInUse(registry, profile) {
		return nil
	}
	if err := (cliauth.Store{Path: a.credentialsPath()}).Delete(profile); err != nil {
		return fmt.Errorf("removing auth profile %s: %w", profile, err)
	}
	return nil
}

func (a *cliApp) profileInUse(registry *contexts.Registry, profile string) bool {
	remaining, err := registry.List()
	if err != nil {
		return true
	}
	for _, item := range remaining {
		if item.Target.AuthProfile == profile {
			return true
		}
	}
	return false
}

func (a *cliApp) listContexts() error {
	registry := a.contextRegistry()
	items, err := registry.List()
	if err != nil {
		return err
	}
	if len(items) == 0 {
		_, err := fmt.Fprintln(a.stdout, "No contexts. Run latchkey auth login --server URL.")
		return err
	}
	selected := ""
	if a.contextName != "" {
		effective, err := registry.Resolve(a.contextName)
		if err != nil {
			return err
		}
		selected = effective.Name
	}
	p := style.New(a.stdout)
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		current := item.Current
		if selected != "" {
			current = item.Name == selected
		}
		name := "  " + p.Bold(item.Name)
		if current {
			name = p.Accent("●") + " " + p.Bold(item.Name)
		}
		rows = append(rows, []string{name, item.Target.Server, dash(item.Target.Tenant)})
	}
	// The name cell is painted here, marker and name separately, so it
	// carries no role for the grid to restyle.
	columns := []style.Column{{Title: "Name"}, {Title: "Server"}, {Title: "Tenant", Role: style.RoleSecondary}}
	return a.table(p.Title("Contexts in", filepath.Base(a.contextPath)), columns, rows)
}

func (a *cliApp) contextAddCommand() *cobra.Command {
	var target contexts.Target
	var force bool
	add := &cobra.Command{
		Use:   "add <name>",
		Short: "Add a context",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := args[0]
			target.Server = strings.TrimRight(target.Server, "/")
			if target.AuthProfile != "" {
				if _, err := (cliauth.Store{Path: a.credentialsPath()}).Get(target.AuthProfile); err != nil {
					return err
				}
			}
			registry := a.contextRegistry()
			existing, err := registry.Resolve(name)
			replacing := err == nil
			if replacing && !force {
				confirmed, err := a.confirm(fmt.Sprintf("Context %q already exists (%s). Replace it?", name, existing.Target.Server))
				if err != nil || !confirmed {
					return err
				}
			}
			if err := registry.Set(name, target); err != nil {
				return err
			}
			if !replacing {
				return printSuccess(a.statusWriter(), "Added context "+name)
			}
			if err := a.removeUnusedProfile(registry, existing.Target.AuthProfile); err != nil {
				return fmt.Errorf("replaced context %s, but %w", name, err)
			}
			return printSuccess(a.statusWriter(), "Replaced context "+name)
		},
	}
	add.Flags().StringVar(&target.Server, "server", "", "Latchkey server `URL`")
	add.Flags().StringVar(&target.Tenant, "tenant", "", "Tenant `ID` that tenant-scoped commands act on")
	add.Flags().StringVar(&target.AuthProfile, "auth-profile", "", "Stored authentication profile `NAME`")
	add.Flags().BoolVar(&force, "force", false, "Replace an existing context without confirmation")
	_ = add.MarkFlagRequired("server")
	return add
}
