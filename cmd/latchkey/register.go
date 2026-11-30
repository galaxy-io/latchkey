package main

import (
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/cmd/internal/cli/style"
)

// readJSON reads a file of protobuf JSON into msg, refusing unknown fields.
func readJSON(path string, msg proto.Message) error {
	data, err := os.ReadFile(path) //nolint:gosec // the file the user named
	if err != nil {
		return err
	}
	if err := protojson.Unmarshal(data, msg); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	return nil
}

func (a *cliApp) registerCommand() *cobra.Command {
	var file string
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "register -f latchkey.manifest.json [--dry-run]",
		Short: "Push a domain's kinds from a manifest, as the product does at startup",
		Long: `Push a domain's kinds from a manifest, as the product does at startup.

The manifest is a RegisterDomainRequest in protobuf JSON, which the SDK's
Registration.Manifest returns. Only the domain's owner may push it, and the
changes the server made are listed. With --dry-run the server checks the
push as it would a real one, keeps nothing and lists what it would change.
A push older than the newest version is ignored, so its kinds are not
checked.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			push := &latchkeyv1.RegisterDomainRequest{}
			if err := readJSON(file, push); err != nil {
				return err
			}
			// The flag alone decides, whatever the manifest says.
			push.ValidateOnly = dryRun
			s, err := a.session()
			if err != nil {
				return err
			}
			resp, err := s.domains().RegisterDomain(cmd.Context(), connect.NewRequest(push))
			if err != nil {
				return s.failed(err)
			}
			// The server stores the version canonical, as v1.3.0 for 1.3.
			version := semver.Canonical("v" + strings.TrimPrefix(push.GetVersion(), "v"))
			newest := resp.Msg.GetNewestVersion()
			older := semver.Compare(version, newest) < 0
			name := push.GetDomain() + " " + version
			switch {
			case dryRun && older:
				return a.printDryRun(name, "The push would change nothing, as it is older than the newest version, "+newest+".", nil)
			case dryRun && !resp.Msg.GetChanged():
				return a.printDryRun(name, "The push would change nothing. The newest version would be "+newest+".", nil)
			case dryRun:
				return a.printDryRun(name, "The push would change "+push.GetDomain()+". Nothing was written.", resp.Msg.GetChanges())
			case older:
				return printSuccess(a.statusWriter(), name+" changed nothing, as the newest version is "+newest)
			case !resp.Msg.GetChanged():
				return printSuccess(a.statusWriter(), name+" changed nothing")
			}
			if err := a.table(style.New(a.stdout).Title("Changes to", name), changeColumns, changeRows(resp.Msg.GetChanges())); err != nil {
				return err
			}
			return printSuccess(a.statusWriter(), fmt.Sprintf("Registered %s at instance revision %d", name, resp.Msg.GetInstanceRevision()))
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "Read the manifest from `PATH`")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Check the push and list what it would change, keeping nothing")
	_ = cmd.MarkFlagRequired("file")
	return cmd
}

var changeColumns = []style.Column{{Title: "Name", Role: style.RolePrimary}, {Title: "Change", Role: style.RoleSecondary}}

// printDryRun writes a dry run's title, the changes the server says the
// push would make, if any, and a line summing it up.
func (a *cliApp) printDryRun(name, summary string, changes []*latchkeyv1.DomainChange) error {
	title := style.New(a.stdout).Title("Dry run of", name)
	if len(changes) == 0 {
		_, err := fmt.Fprintf(a.stdout, "%s\n\n%s%s\n", title, style.Indent, summary)
		return err
	}
	if err := a.table(title, changeColumns, changeRows(changes)); err != nil {
		return err
	}
	_, err := fmt.Fprintf(a.stdout, "\n%s%s\n", style.Indent, summary)
	return err
}

// changeRows describes a push's changes, one row a kind or domain. A kind
// the push both adds to and retires from has two changes, which read
// better as one from its first before to its last after.
func changeRows(changes []*latchkeyv1.DomainChange) [][]string {
	names := make([]string, 0, len(changes))
	merged := map[string]*latchkeyv1.DomainChange{}
	for _, c := range changes {
		name, _ := c.GetAfter().AsMap()["name"].(string)
		if first, ok := merged[name]; ok {
			first.After = c.GetAfter()
			continue
		}
		merged[name] = &latchkeyv1.DomainChange{Before: c.GetBefore(), After: c.GetAfter()}
		names = append(names, name)
	}
	rows := make([][]string, len(names))
	for i, name := range names {
		rows[i] = changeRow(name, merged[name])
	}
	return rows
}

// changeRow is the name behind + for new, - for retired or ~ for changed,
// then the actions added and retired and each other field that changed
// with its new value.
func changeRow(name string, c *latchkeyv1.DomainChange) []string {
	before, after := c.GetBefore().AsMap(), c.GetAfter().AsMap()
	isNew := c.GetBefore() == nil
	was, now := texts(before["actions"]), texts(after["actions"])
	sign, parts := "~", []string(nil)
	if isNew {
		sign, parts = "+", []string{"new, " + strings.Join(now, " ")}
	}
	if added := without(now, was); !isNew && len(added) > 0 {
		parts = append(parts, "adds "+strings.Join(added, " "))
	}
	if gone := without(was, now); len(gone) > 0 {
		parts = append(parts, "retires "+strings.Join(gone, " "))
	}
	if !isNew && after["retired"] == true && before["retired"] != true {
		sign, parts = "-", append(parts, "retired")
	}
	// A field the change removes is in before alone.
	fields := maps.Clone(before)
	maps.Copy(fields, after)
	for _, field := range slices.Sorted(maps.Keys(fields)) {
		value, set := after[field]
		switch {
		case field == "name" || field == "actions" || field == "retired":
			continue
		case reflect.DeepEqual(before[field], value):
			continue
		case isNew && value == false:
			continue
		}
		text := "none"
		if s, ok := value.(string); ok {
			text = strconv.Quote(s)
		} else if set {
			text = fmt.Sprint(value)
		}
		parts = append(parts, strings.ReplaceAll(field, "_", " ")+" "+text)
	}
	return []string{sign + " " + name, strings.Join(parts, ", ")}
}

// texts reads a JSON list of strings.
func texts(list any) []string {
	items, _ := list.([]any)
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = fmt.Sprint(item)
	}
	return out
}

// without is the items of a that are not in b.
func without(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(item string) bool { return slices.Contains(b, item) })
}
