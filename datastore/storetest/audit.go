package storetest

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
)

// testAuditReads checks ListAudit against the tenant's rows: every entry,
// newest first, each filter alone and together, pages, and nothing from
// another tenant or the instance.
func testAuditReads(t *testing.T, f *fixture) {
	ctx := t.Context()
	// Two groups in one write share a time on Postgres, so only the id
	// orders them. Then a write by someone else, through an impersonator.
	f.mustWrite(t, 1, func(tx datastore.TenantTx) error {
		if _, err := tx.CreateGroup(ctx, "first"); err != nil {
			return err
		}
		_, err := tx.CreateGroup(ctx, "second")
		return err
	})
	staff := datastore.Actor{ID: "user:other", Impersonator: "staff:sam"}
	if _, err := f.s.WriteTenant(ctx, f.tenant, staff, func(tx datastore.TenantTx) error {
		_, err := tx.AddSubject(ctx, datastore.SubjectSpec{Subject: user("u-1"), DisplayName: "One"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Another tenant's writes never show.
	other := newTenantID()
	if _, _, err := f.s.EnsureTenant(ctx, other, nil, actor); err != nil {
		t.Fatal(err)
	}

	rows := f.audits(t, f.tenant) // oldest first
	slices.Reverse(rows)
	list := func(t *testing.T, filter datastore.AuditFilter, p datastore.Page) ([]datastore.AuditEntry, int) {
		t.Helper()
		var (
			entries []datastore.AuditEntry
			total   int
		)
		if _, err := f.s.ReadTenant(ctx, f.tenant, func(tx datastore.TenantReadTx) error {
			var err error
			entries, total, err = tx.ListAudit(ctx, filter, p)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return entries, total
	}
	ops := func(entries []datastore.AuditEntry) []string {
		out := make([]string, 0, len(entries))
		for _, e := range entries {
			out = append(out, e.Operation)
		}
		return out
	}

	all, total := list(t, datastore.AuditFilter{}, datastore.Page{Limit: 100})
	if total != len(rows) || len(all) != len(rows) {
		t.Fatalf("ListAudit = %d entries (total %d), the table holds %d", len(all), total, len(rows))
	}
	for i, e := range all {
		row := rows[i]
		if e.Tenant != f.tenant || e.Operation != row.Operation || e.Revision != row.Revision || e.Actor != row.Actor ||
			e.Impersonator != row.Impersonator || e.ID == "" || e.CreatedAt.IsZero() {
			t.Errorf("entry %d = %+v, want %+v in tenant %s", i, e, row, f.tenant)
		}
		if i > 0 && e.CreatedAt.After(all[i-1].CreatedAt) {
			t.Errorf("entry %d is newer than entry %d: not newest first", i, i-1)
		}
	}
	// The newest is the impersonated write, then the two groups, second
	// first, though they share a write.
	if got := all[0]; got.Operation != "subject.create" || got.Actor != "user:other" || got.Impersonator != "staff:sam" {
		t.Errorf("newest entry = %+v", got)
	}
	var second, first map[string]any
	if err := json.Unmarshal(all[1].After, &second); err != nil || second["name"] != "second" {
		t.Errorf("second newest = %s, %v; want the second group's create", all[1].After, err)
	}
	if err := json.Unmarshal(all[2].After, &first); err != nil || first["name"] != "first" {
		t.Errorf("third newest = %s, %v; want the first group's create", all[2].After, err)
	}
	if all[1].Before != nil {
		t.Errorf("a create's before = %s, want none", all[1].Before)
	}

	checkAuditFilters(t, all, list, ops)

	page, total := list(t, datastore.AuditFilter{}, datastore.Page{Offset: 1, Limit: 2})
	if total != len(rows) || len(page) != 2 || page[0].ID != all[1].ID || page[1].ID != all[2].ID {
		t.Errorf("page 2 of 2 = %v (total %d)", ops(page), total)
	}
}

// checkAuditFilters checks each filter alone and together against the
// tenant's entries, all of them newest first.
func checkAuditFilters(t *testing.T, all []datastore.AuditEntry,
	list func(*testing.T, datastore.AuditFilter, datastore.Page) ([]datastore.AuditEntry, int),
	ops func([]datastore.AuditEntry) []string,
) {
	for name, c := range map[string]struct {
		f    datastore.AuditFilter
		want []string
	}{
		"an entity":              {datastore.AuditFilter{Entity: "group"}, []string{"group.create", "group.create", "group.create"}},
		"an entity's prefix":     {datastore.AuditFilter{Entity: "grou"}, nil},
		"an operation":           {datastore.AuditFilter{Entity: "group.create"}, nil},
		"an actor":               {datastore.AuditFilter{Actor: "user:other"}, []string{"subject.create"}},
		"an actor and an entity": {datastore.AuditFilter{Actor: "user:other", Entity: "group"}, nil},
		"since the future":       {datastore.AuditFilter{Since: time.Now().Add(time.Hour)}, nil},
	} {
		got, total := list(t, c.f, datastore.Page{Limit: 100})
		if total != len(c.want) || !slices.Equal(ops(got), c.want) {
			t.Errorf("%s: ListAudit = %v (total %d), want %v", name, ops(got), total, c.want)
		}
	}
	// Since includes the moment itself, and everything after it.
	since, total := list(t, datastore.AuditFilter{Since: all[2].CreatedAt}, datastore.Page{Limit: 100})
	if total < 3 || !slices.Equal(ops(since[:3]), ops(all[:3])) {
		t.Errorf("since the first group: %v (total %d)", ops(since), total)
	}
	// Writes close together can share the log's clock tick, so since the
	// newest may also return older writes, but never one before since.
	newest := all[0].CreatedAt
	got, _ := list(t, datastore.AuditFilter{Since: newest}, datastore.Page{Limit: 100})
	if len(got) == 0 || got[0].ID != all[0].ID {
		t.Errorf("since the newest: %v, want the newest first", ops(got))
	}
	for _, e := range got {
		if e.CreatedAt.Before(newest) {
			t.Errorf("since the newest returned %s from %v, before %v", e.Operation, e.CreatedAt, newest)
		}
	}
	// A since between two ticks of the log's clock rounds up, never down: one
	// nanosecond after the newest entry leaves nothing.
	after, total := list(t, datastore.AuditFilter{Since: newest.Add(time.Nanosecond)}, datastore.Page{Limit: 100})
	if total != 0 || len(after) != 0 {
		t.Errorf("since just after the newest: %v (total %d), want none", ops(after), total)
	}
}

// testInstanceAuditReads checks the instance-level entries hold the
// fixture's domain registration and never a tenant's entry.
func testInstanceAuditReads(t *testing.T, f *fixture) {
	ctx := t.Context()
	entries, total, err := f.s.ListInstanceAudit(ctx, datastore.AuditFilter{Entity: "kind"}, datastore.Page{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if total < len(entries) {
		t.Errorf("total %d is less than the %d entries returned", total, len(entries))
	}
	var mine []string
	for _, e := range entries {
		if e.Tenant != "" || e.Operation != "kind.upsert" {
			t.Errorf("instance entry %+v", e)
		}
		var after map[string]any
		if err := json.Unmarshal(e.After, &after); err == nil {
			if name, _ := after["name"].(string); len(name) > len(f.domain) && name[:len(f.domain)+1] == f.domain+"." {
				mine = append(mine, name)
			}
		}
	}
	slices.Sort(mine)
	if want := []string{f.kind("host"), f.kind("pipeline"), f.kind("run")}; !slices.Equal(mine, want) {
		t.Errorf("this domain's kinds in the instance log = %v, want %v", mine, want)
	}
	// The fixture's tenant was provisioned by the same actor, yet its entries
	// stay out of the instance log.
	all, _, err := f.s.ListInstanceAudit(ctx, datastore.AuditFilter{Actor: actor.ID}, datastore.Page{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range all {
		if e.Tenant != "" {
			t.Errorf("a tenant's entry in the instance log: %+v", e)
		}
	}
	if _, _, err := f.s.ListInstanceAudit(ctx, datastore.AuditFilter{}, datastore.Page{}); err == nil {
		t.Error("a page with no limit was accepted")
	}
}
