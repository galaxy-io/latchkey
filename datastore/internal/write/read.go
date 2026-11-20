package write

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Reader implements datastore.TenantReader over one backend's read-only
// transactions. Each store embeds it next to Writer.
type Reader struct {
	run func(ctx context.Context, fn func(Queries) error) error
}

var (
	_ datastore.TenantReader        = Reader{}
	_ datastore.InstanceAuditReader = Reader{}
)

// NewReader returns a Reader that runs each read through run, which must
// call fn in one transaction that sees one consistent state of the
// database, and never commit a change.
func NewReader(run func(ctx context.Context, fn func(Queries) error) error) Reader {
	return Reader{run: run}
}

// ReadTenant runs fn over one tenant; see datastore.TenantReader.
func (r Reader) ReadTenant(ctx context.Context, tenantID string, fn func(datastore.TenantReadTx) error) (uint64, error) {
	var (
		rev   int64
		fnErr error // returned as fn gave it, unwrapped by the backend
	)
	err := r.run(ctx, func(q Queries) error {
		fnErr = nil
		if !datastore.ValidTenantID(tenantID) {
			return fmt.Errorf("%w: %q", datastore.ErrTenantNotProvisioned, tenantID)
		}
		var (
			found bool
			err   error
		)
		if rev, found, err = q.TenantRevision(ctx, tenantID); err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("%w: %s", datastore.ErrTenantNotProvisioned, tenantID)
		}
		fnErr = fn(readTx{q: q, tenant: tenantID})
		return fnErr
	})
	if fnErr != nil {
		return 0, fnErr
	}
	if err != nil {
		return 0, err
	}
	return uint64(rev), nil //nolint:gosec // revisions start at zero and only grow
}

// ListInstanceAudit lists the instance-level audit entries; see
// datastore.InstanceAuditReader.
func (r Reader) ListInstanceAudit(ctx context.Context, f datastore.AuditFilter, p datastore.Page) ([]datastore.AuditEntry, int, error) {
	if err := checkPage(p); err != nil {
		return nil, 0, err
	}
	var (
		entries []datastore.AuditEntry
		total   int
	)
	err := r.run(ctx, func(q Queries) error {
		var err error
		entries, total, err = q.ListInstanceAudit(ctx, f, p)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return entries, total, nil
}

// readTx is a tenant's reads inside one transaction, read-only or a write.
type readTx struct {
	q      Queries
	tenant string
}

var _ datastore.TenantReadTx = readTx{}

func (t readTx) IsAdmin(ctx context.Context, s engine.Subject) (bool, error) {
	// The query reads an empty subject as any subject, so one that names no
	// one must never reach it.
	if s.Type == "" || s.ID == "" {
		return false, nil
	}
	return t.q.IsAdmin(ctx, t.tenant, s)
}

func (t readTx) ListRoles(ctx context.Context, p datastore.Page) ([]datastore.Role, int, error) {
	if err := checkPage(p); err != nil {
		return nil, 0, err
	}
	return t.q.ListRoles(ctx, t.tenant, p)
}

func (t readTx) GetRole(ctx context.Context, name string) (datastore.Role, error) {
	role, found, err := t.q.GetRole(ctx, t.tenant, name)
	if err != nil {
		return datastore.Role{}, err
	}
	if !found {
		return datastore.Role{}, fmt.Errorf("%w: role %q", datastore.ErrNotFound, name)
	}
	return role, nil
}

func (t readTx) ListBindings(ctx context.Context, f datastore.BindingFilter, p datastore.Page) ([]datastore.Binding, int, error) {
	if err := checkPage(p); err != nil {
		return nil, 0, err
	}
	if (f.MemberType == "") != (f.MemberID == "") || (f.Kind == "") != (f.ResourceID == "") || (f.TenantScope && f.Kind != "") {
		return nil, 0, fmt.Errorf("%w: binding filter %+v", datastore.ErrInvalid, f)
	}
	if f.MemberType == engine.MemberGroup {
		id, err := canonicalID("group", f.MemberID)
		if err != nil {
			return nil, 0, nil // no group has that id, so no binding names it
		}
		f.MemberID = id
	}
	return t.q.ListBindings(ctx, t.tenant, f, p)
}

func (t readTx) ListGroups(ctx context.Context, search string, p datastore.Page) ([]datastore.Group, int, error) {
	if err := checkPage(p); err != nil {
		return nil, 0, err
	}
	return t.q.ListGroups(ctx, t.tenant, asciiLower(search), p)
}

func (t readTx) ListMembers(ctx context.Context, groupID string, p datastore.Page) ([]engine.Subject, int, error) {
	if err := checkPage(p); err != nil {
		return nil, 0, err
	}
	id, err := canonicalID("group", groupID)
	if err != nil {
		return nil, 0, err
	}
	g, found, err := t.q.GetGroup(ctx, t.tenant, id)
	if err != nil {
		return nil, 0, err
	}
	if !found {
		return nil, 0, fmt.Errorf("%w: group %s", datastore.ErrNotFound, groupID)
	}
	if g.Source == datastore.GroupBuiltin {
		return t.q.ListActiveUsers(ctx, t.tenant, p)
	}
	return t.q.ListGroupMembers(ctx, t.tenant, id, p)
}

func (t readTx) ListSubjects(ctx context.Context, search string, p datastore.Page) ([]datastore.Subject, int, error) {
	if err := checkPage(p); err != nil {
		return nil, 0, err
	}
	return t.q.ListSubjects(ctx, t.tenant, asciiLower(search), p)
}

func (t readTx) GetSubject(ctx context.Context, s engine.Subject) (datastore.Subject, error) {
	subject, found, err := t.q.GetSubject(ctx, t.tenant, s)
	if err != nil {
		return datastore.Subject{}, err
	}
	if !found {
		return datastore.Subject{}, fmt.Errorf("%w: subject %v", datastore.ErrNotFound, s)
	}
	return subject, nil
}

func (t readTx) ListAudit(ctx context.Context, f datastore.AuditFilter, p datastore.Page) ([]datastore.AuditEntry, int, error) {
	if err := checkPage(p); err != nil {
		return nil, 0, err
	}
	return t.q.ListTenantAudit(ctx, t.tenant, f, p)
}

// asciiLower lowers a search's ASCII letters only. The queries fold only
// ASCII letters in the columns, the one folding SQLite's lower and
// Postgres's lower under COLLATE "C" share, so a search for "ZOLA" finds
// "Zola" on both, and "émile" finds "Émile" on neither.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, s)
}

// checkPage refuses a page that could return no rows by construction, make
// the database skip a negative count, or overflow the 32-bit limit and
// offset the queries take.
func checkPage(p datastore.Page) error {
	if p.Limit <= 0 || p.Offset < 0 || p.Limit > math.MaxInt32 || p.Offset > math.MaxInt32 {
		return fmt.Errorf("%w: page %+v", datastore.ErrInvalid, p)
	}
	return nil
}
