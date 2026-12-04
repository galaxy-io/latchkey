// Package export moves an embedded install's policy from its SQLite file
// into Postgres, for a product moving from embedded to service mode.
package export

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/galaxy-io/latchkey/datastore/postgres"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
)

var (
	// ErrSchemaVersion means the file or the target is not at the migration
	// this build ships.
	ErrSchemaVersion = errors.New("export: schema version")
	// ErrNotEmpty means the target already holds a policy. Domains that only
	// have the owner a started service configured do not count.
	ErrNotEmpty = errors.New("export: the target already holds a policy")
)

// Result is what Copy moved.
type Result struct {
	Tenants []string       // the tenants copied, sorted
	Rows    map[string]int // rows copied per table
}

// Copy moves an embedded install from its SQLite file at sqlitePath into the
// Postgres database at postgresDSN, which has Latchkey's roles and schema and
// which postgresDSN reaches as latchkey_app. Both must be at the migration
// this build ships. The file is opened read only, so
// the product must be stopped. Copy runs in one transaction: it copies every
// row but the built-in roles, keeps revisions and audit history, keeps a
// domain owner the target already has, audits the export as policy.import by
// "export", and on commit sends one NOTIFY per tenant and one for the
// instance.
func Copy(ctx context.Context, sqlitePath, postgresDSN string) (Result, error) {
	if _, err := os.Stat(sqlitePath); err != nil {
		return Result{}, fmt.Errorf("export: %w", err)
	}
	src, err := sql.Open("sqlite", (&url.URL{Scheme: "file", OmitHost: true, Path: sqlitePath, RawQuery: "mode=ro"}).String())
	if err != nil {
		return Result{}, fmt.Errorf("export: open %s: %w", sqlitePath, err)
	}
	defer func() { _ = src.Close() }()
	if err := atBuild(ctx, sqlitePath, src, sqlite.SchemaVersions); err != nil {
		return Result{}, err
	}
	// One snapshot of the file, so revisions match the rows copied.
	read, err := src.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Result{}, fmt.Errorf("export: read %s: %w", sqlitePath, err)
	}
	defer func() { _ = read.Rollback() }()

	cfg, err := pgx.ParseConfig(postgresDSN)
	if err != nil {
		return Result{}, fmt.Errorf("export: %w", err)
	}
	dstDB := stdlib.OpenDB(*cfg)
	defer func() { _ = dstDB.Close() }()
	if err := atBuild(ctx, "the target", dstDB, postgres.SchemaVersions); err != nil {
		return Result{}, err
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return Result{}, fmt.Errorf("export: %w", err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("export: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	// Held to commit, so neither another export nor a running service can
	// provision a tenant between the check and the copy.
	if _, err := tx.Exec(ctx, "LOCK TABLE access_revision IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return Result{}, fmt.Errorf("export: lock the target: %w", err)
	}
	// Take the row lock that instance writes take first, so a concurrent
	// instance write either commits before the check or waits for the export.
	if _, err := tx.Exec(ctx, "SELECT revision FROM instance_revision FOR UPDATE"); err != nil {
		return Result{}, fmt.Errorf("export: lock the instance revision: %w", err)
	}
	if err := empty(ctx, tx); err != nil {
		return Result{}, err
	}
	res := Result{Rows: map[string]int{}}
	if res.Rows["domains"], err = copyDomains(ctx, read, tx); err != nil {
		return Result{}, err
	}
	for _, t := range tables {
		if res.Rows[t.name], err = t.copy(ctx, read, tx); err != nil {
			return Result{}, err
		}
	}
	if res.Tenants, err = finish(ctx, read, tx); err != nil {
		return Result{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Result{}, fmt.Errorf("export: %w", err)
	}
	return res, nil
}

// finish moves the instance revision past both sides, audits the export and
// queues the notifications, and returns the tenants copied.
func finish(ctx context.Context, read *sql.Tx, tx pgx.Tx) ([]string, error) {
	var instance int64
	if err := read.QueryRowContext(ctx, "SELECT revision FROM instance_revision").Scan(&instance); err != nil {
		return nil, fmt.Errorf("export: read the instance revision: %w", err)
	}
	// Past both the file's and the target's own, so a running replica sees
	// the instance move and reloads the kinds, and the export's audit entry
	// has a revision of its own.
	var revision int64
	if err := tx.QueryRow(ctx, "UPDATE instance_revision SET revision = GREATEST(revision, $1) + 1 RETURNING revision", instance).Scan(&revision); err != nil {
		return nil, fmt.Errorf("export: write the instance revision: %w", err)
	}
	rows, err := tx.Query(ctx, "SELECT tenant_id FROM access_revision ORDER BY tenant_id")
	if err != nil {
		return nil, fmt.Errorf("export: %w", err)
	}
	tenants, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("export: %w", err)
	}
	// The export's own entry, after the history it copied.
	imported, err := json.Marshal(map[string][]string{"tenants": tenants})
	if err != nil {
		return nil, fmt.Errorf("export: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO audit_log (revision, actor, operation, after) VALUES ($1, 'export', 'policy.import', $2)", revision, imported); err != nil {
		return nil, fmt.Errorf("export: audit: %w", err)
	}
	// Delivered on commit, so replicas reload what was copied.
	for _, notify := range []string{
		"SELECT pg_notify('latchkey', tenant_id || ':' || revision) FROM access_revision",
		"SELECT pg_notify('latchkey', 'instance:' || revision) FROM instance_revision",
	} {
		if _, err := tx.Exec(ctx, notify); err != nil {
			return nil, fmt.Errorf("export: notify: %w", err)
		}
	}
	return tenants, nil
}

// atBuild refuses a database not at the migration this build ships.
func atBuild(ctx context.Context, what string, db *sql.DB, versions func(context.Context, *sql.DB) (int64, int64, error)) error {
	current, built, err := versions(ctx, db)
	if err != nil {
		return fmt.Errorf("%w: reading %s's: %w", ErrSchemaVersion, what, err)
	}
	if current != built {
		return fmt.Errorf("%w: %s is at migration %d, this build ships %d", ErrSchemaVersion, what, current, built)
	}
	return nil
}

// empty refuses a target that holds any policy. Domain rows with only an
// owner are what a started service writes from its configuration.
func empty(ctx context.Context, tx pgx.Tx) error {
	var rows int64
	if err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM access_revision) + (SELECT count(*) FROM kinds) +
		(SELECT count(*) FROM roles WHERE NOT builtin) + (SELECT count(*) FROM subjects) +
		(SELECT count(*) FROM groups) + (SELECT count(*) FROM bindings) +
		(SELECT count(*) FROM domains WHERE newest_version IS NOT NULL OR display_name IS NOT NULL OR logo_url IS NOT NULL)`).Scan(&rows); err != nil {
		return fmt.Errorf("export: %w", err)
	}
	if rows > 0 {
		return ErrNotEmpty
	}
	return nil
}

// copyDomains copies every domain but its database role, which means
// nothing in service mode. A domain the target has keeps its owner.
func copyDomains(ctx context.Context, src *sql.Tx, tx pgx.Tx) (int, error) {
	rows, err := src.QueryContext(ctx, "SELECT name, owner_type, owner_id, newest_version, registered_at, display_name, logo_url FROM domains ORDER BY name")
	if err != nil {
		return 0, fmt.Errorf("export: read domains: %w", err)
	}
	defer func() { _ = rows.Close() }()
	n := 0
	for rows.Next() {
		var name, ownerType, ownerID, registered string
		var version, display, logo sql.NullString
		if err := rows.Scan(&name, &ownerType, &ownerID, &version, &registered, &display, &logo); err != nil {
			return 0, fmt.Errorf("export: read domains: %w", err)
		}
		at, err := time.Parse(time.RFC3339Nano, registered)
		if err != nil {
			return 0, fmt.Errorf("export: domain %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO domains (name, owner_type, owner_id, newest_version, registered_at, display_name, logo_url)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (name) DO UPDATE SET newest_version = excluded.newest_version,
				registered_at = excluded.registered_at, display_name = excluded.display_name, logo_url = excluded.logo_url`,
			name, ownerType, ownerID, version, at, display, logo); err != nil {
			return 0, fmt.Errorf("export: write domain %s: %w", name, err)
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("export: read domains: %w", err)
	}
	return n, nil
}

// table is one table to copy as it is, converting each column from SQLite's
// storage to Postgres's type.
type table struct {
	name   string
	filter string // a WHERE or ORDER BY clause for the read
	cols   []column
}

type column struct {
	name    string
	convert func(any) (any, error) // from the SQLite value, nil for NULL
}

// In foreign key order. Built-in roles exist on both sides with the same
// ids, so only custom roles and their permissions are copied. Audit rows go
// in oldest first and take the target's ids.
var tables = []table{
	{"kinds", "ORDER BY name", []column{
		text("name"), text("domain"), textArray("actions"), boolean("admin_only"), boolean("resource_scoped"),
		text("parent_kind"), timestamp("retired_at"), text("display_name"),
	}},
	{"roles", "WHERE tenant_id IS NOT NULL ORDER BY id", []column{
		uuid("id"), text("tenant_id"), text("name"), boolean("builtin"), text("description"), text("created_by"), timestamp("created_at"),
	}},
	{"role_permissions", "WHERE role_id IN (SELECT id FROM roles WHERE tenant_id IS NOT NULL) ORDER BY role_id", []column{
		uuid("role_id"), text("kind_pattern"), text("action"),
	}},
	{"subjects", "ORDER BY tenant_id", []column{
		text("tenant_id"), text("type"), text("id"), text("source"), boolean("active"), integer("source_version"),
		text("display_name"), text("email"),
	}},
	{"groups", "ORDER BY tenant_id", []column{
		text("tenant_id"), uuid("id"), text("name"), text("source"), text("external_id"), integer("source_version"), timestamp("deleted_at"),
	}},
	{"group_members", "ORDER BY tenant_id", []column{
		text("tenant_id"), uuid("group_id"), text("subject_type"), text("subject_id"),
	}},
	{"bindings", "ORDER BY tenant_id", []column{
		text("tenant_id"), uuid("id"), uuid("role_id"), text("member_type"), text("member_id"), text("kind"), text("resource_id"),
		text("created_by"), timestamp("created_at"),
	}},
	{"access_revision", "ORDER BY tenant_id", []column{
		text("tenant_id"), integer("revision"),
	}},
	{"audit_log", "ORDER BY id", []column{
		text("tenant_id"), integer("revision"), text("actor"), text("impersonator"), text("operation"),
		jsonb("before"), jsonb("after"), timestamp("created_at"),
	}},
}

// copy streams the table from src into tx with COPY, and returns the rows
// copied.
func (t table) copy(ctx context.Context, src *sql.Tx, tx pgx.Tx) (int, error) {
	names := make([]string, len(t.cols))
	for i, c := range t.cols {
		names[i] = c.name
	}
	rows, err := src.QueryContext(ctx, "SELECT "+strings.Join(names, ", ")+" FROM "+t.name+" "+t.filter) //nolint:gosec // names are this file's constants
	if err != nil {
		return 0, fmt.Errorf("export: read %s: %w", t.name, err)
	}
	defer func() { _ = rows.Close() }()
	raw := make([]any, len(t.cols))
	ptrs := make([]any, len(t.cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	n, err := tx.CopyFrom(ctx, pgx.Identifier{t.name}, names, pgx.CopyFromFunc(func() ([]any, error) {
		if !rows.Next() {
			return nil, rows.Err()
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		values := make([]any, len(t.cols))
		for i, c := range t.cols {
			v, err := c.convert(raw[i])
			if err != nil {
				return nil, fmt.Errorf("column %s: %w", c.name, err)
			}
			values[i] = v
		}
		return values, nil
	}))
	if err != nil {
		return 0, fmt.Errorf("export: copy %s: %w", t.name, err)
	}
	return int(n), nil
}

func text(name string) column {
	return column{name, func(v any) (any, error) {
		switch v := v.(type) {
		case nil:
			return nil, nil
		case string:
			return v, nil
		case []byte:
			return string(v), nil
		}
		return nil, fmt.Errorf("%T is not text", v)
	}}
}

func integer(name string) column {
	return column{name, func(v any) (any, error) {
		switch v := v.(type) {
		case nil, int64:
			return v, nil
		}
		return nil, fmt.Errorf("%T is not an integer", v)
	}}
}

// boolean converts SQLite's 0 and 1.
func boolean(name string) column {
	return column{name, func(v any) (any, error) {
		i, ok := v.(int64)
		if !ok {
			return nil, fmt.Errorf("%T is not a boolean", v)
		}
		return i != 0, nil
	}}
}

// timestamp parses the RFC 3339 text SQLite stores.
func timestamp(name string) column {
	return column{name, func(v any) (any, error) {
		s, err := text(name).convert(v)
		if s == nil || err != nil {
			return nil, err
		}
		return time.Parse(time.RFC3339Nano, s.(string))
	}}
}

func uuid(name string) column {
	return column{name, func(v any) (any, error) {
		var u pgtype.UUID
		if err := u.Scan(v); err != nil {
			return nil, err
		}
		return u, nil
	}}
}

// textArray converts a JSON array of strings to text[].
func textArray(name string) column {
	return column{name, func(v any) (any, error) {
		s, err := text(name).convert(v)
		if s == nil || err != nil {
			return nil, err
		}
		var out []string
		if err := json.Unmarshal([]byte(s.(string)), &out); err != nil {
			return nil, err
		}
		return out, nil
	}}
}

// jsonb passes JSON text through as jsonb.
func jsonb(name string) column {
	return column{name, func(v any) (any, error) {
		s, err := text(name).convert(v)
		if s == nil || err != nil {
			return nil, err
		}
		return []byte(s.(string)), nil
	}}
}
