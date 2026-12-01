//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/postgres"
	"github.com/galaxy-io/latchkey/embedded"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
)

// purgeSetup is a database where filament and alchemy each registered one
// resource-scoped kind, and derek holds a binding on pipeline p1, pipeline
// p2 and function f1 in tenant acme.
type purgeSetup struct {
	db string
	s  *postgres.Store
}

const (
	pipelineKind = "filament.pipeline"
	functionKind = "alchemy.function"
)

func newPurgeSetup(t *testing.T) purgeSetup {
	t.Helper()
	ctx := t.Context()
	p := purgeSetup{db: database(t, migratedTemplate)}
	p.s = open(t, appDSN(p.db))
	actor := datastore.Actor{ID: "user:tester"}
	if _, _, err := p.s.EnsureTenant(ctx, "acme", nil, actor); err != nil {
		t.Fatal(err)
	}
	if _, err := p.s.WriteInstance(ctx, actor, func(tx datastore.InstanceTx) error {
		if err := tx.SetDomainOwners(ctx, map[string]engine.Subject{
			"filament": {Type: engine.Service, ID: "filament"},
			"alchemy":  {Type: engine.Service, ID: "alchemy"},
		}); err != nil {
			return err
		}
		for domain, kind := range map[string]string{"filament": pipelineKind, "alchemy": functionKind} {
			if _, _, err := tx.RegisterDomain(ctx, datastore.DomainSpec{Name: domain, Version: "v1.0.0", Kinds: []engine.Kind{
				{Name: kind, Actions: []engine.Action{engine.Read, engine.Update}, ResourceScoped: true},
			}}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.s.WriteTenant(ctx, "acme", actor, func(tx datastore.TenantTx) error {
		if _, err := tx.AddSubject(ctx, datastore.SubjectSpec{Subject: engine.Subject{Type: engine.User, ID: "derek"}}); err != nil {
			return err
		}
		for _, r := range [][2]string{{pipelineKind, "p1"}, {pipelineKind, "p2"}, {functionKind, "f1"}} {
			if _, err := tx.CreateBinding(ctx, datastore.BindingSpec{
				Role: "creator", MemberType: engine.MemberUser, MemberID: "derek", Kind: r[0], ResourceID: r[1],
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return p
}

// role creates a login role for t, a member of latchkey_purger when purger
// is set, and connects as it.
func (p purgeSetup) role(t *testing.T, suffix string, purger bool) (string, *pgx.Conn) {
	t.Helper()
	ctx := t.Context()
	name := p.db + "_" + suffix
	create := "CREATE ROLE " + name + " LOGIN PASSWORD 'product'"
	if purger {
		create += " IN ROLE latchkey_purger"
	}
	if err := exec(ctx, superDSN, create); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, connString(p.db, name, "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = conn.Close(context.Background())
		if err := exec(context.Background(), superDSN, "DROP ROLE "+name); err != nil {
			t.Error(err)
		}
	})
	return name, conn
}

// setDBRole records role as the one domain's product purges with.
func (p purgeSetup) setDBRole(t *testing.T, domain, role string) {
	t.Helper()
	if _, err := p.s.WriteInstance(t.Context(), datastore.Actor{ID: "config"}, func(tx datastore.InstanceTx) error {
		return tx.SetDomainDBRole(t.Context(), domain, role)
	}); err != nil {
		t.Fatal(err)
	}
}

// bound reports whether derek still holds a binding on the resource.
func (p purgeSetup) bound(t *testing.T, kind, id string) bool {
	t.Helper()
	tenant, err := p.s.LoadTenant(t.Context(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range tenant.Bindings {
		if b.Kind == kind && b.ResourceID == id {
			return true
		}
	}
	return false
}

// The role a product embeds with purges a deleted resource's bindings inside
// its own transaction: a rollback keeps them, and a commit removes them at
// the next revision.
func TestPurgeResourceInTransaction(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := newPurgeSetup(t)
	product, conn := p.role(t, "filament", true)
	p.setDBRole(t, "filament", product)

	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.PurgeResource(ctx, tx, "acme", pipelineKind, "p1"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if !p.bound(t, pipelineKind, "p1") {
		t.Fatal("a rolled back purge removed the binding")
	}

	revs, err := p.s.Revisions(ctx, []string{"acme"})
	if err != nil {
		t.Fatal(err)
	}
	tx, err = conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := postgres.PurgeResource(ctx, tx, "acme", pipelineKind, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if want := revs.Tenants["acme"] + 1; rev != want {
		t.Errorf("revision = %d, want %d", rev, want)
	}
	if p.bound(t, pipelineKind, "p1") || !p.bound(t, pipelineKind, "p2") {
		t.Error("the purge did not remove exactly p1's binding")
	}
	if rev, err := postgres.PurgeResource(ctx, conn, "acme", pipelineKind, "p1"); err != nil || rev != 0 {
		t.Errorf("purging again = %d, %v; want 0", rev, err)
	}
	// A purge names its tenant: p2 in another tenant leaves acme's alone.
	if rev, err := postgres.PurgeResource(ctx, conn, "initech", pipelineKind, "p2"); err != nil || rev != 0 || !p.bound(t, pipelineKind, "p2") {
		t.Errorf("purging p2 in initech = %d, %v; want 0 and acme's binding kept", rev, err)
	}
}

// Only the role recorded for a domain may purge, only that domain's kinds,
// and only as a member of latchkey_purger.
func TestPurgeResourceRefuses(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := newPurgeSetup(t)
	product, conn := p.role(t, "filament", true)
	p.setDBRole(t, "filament", product)
	_, stranger := p.role(t, "stranger", true)
	outsider, outsiderConn := p.role(t, "outsider", false)
	p.setDBRole(t, "alchemy", outsider)

	for name, tc := range map[string]struct {
		q        postgres.Querier
		kind, id string
	}{
		"another domain's kind":      {conn, functionKind, "f1"},
		"a role not recorded":        {stranger, pipelineKind, "p2"},
		"a role outside the grant":   {outsiderConn, functionKind, "f1"},
		"a kind no domain registers": {conn, "filament.nothing", "p2"},
	} {
		if _, err := postgres.PurgeResource(ctx, tc.q, "acme", tc.kind, tc.id); err == nil {
			t.Errorf("%s: purged", name)
		}
	}
	if !p.bound(t, functionKind, "f1") || !p.bound(t, pipelineKind, "p2") {
		t.Error("a refused purge removed a binding")
	}
	// Clearing the role takes the right away.
	p.setDBRole(t, "filament", "")
	if _, err := postgres.PurgeResource(ctx, conn, "acme", pipelineKind, "p2"); err == nil {
		t.Error("a cleared role purged")
	}
}

// nobody authenticates no one.
type nobody struct{}

func (nobody) Authenticate(context.Context, http.Header) (identity.Caller, error) {
	return identity.Caller{}, errors.New("no callers")
}

// Embedded mode over Postgres: the product records its role with
// WithDBRole, purges inside its own transaction, and a check at the purge's
// revision denies.
func TestEmbeddedOverPostgres(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := newPurgeSetup(t)
	product, conn := p.role(t, "filament", true)
	lk, err := embedded.New(ctx, p.s, "filament", nobody{}, embedded.WithDBRole(product))
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		lk.Run(runCtx)
	}()
	t.Cleanup(func() { stop(); <-ran })

	derek := &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "derek"}
	// check asks for p1 and p2 at rev. p2 keeps its binding throughout, so
	// a check that timed out waiting for rev would show as p2 denied.
	check := func(rev uint64) (p1, p2 bool) {
		t.Helper()
		var checks []*latchkeyv1.CheckRequest
		for _, id := range []string{"p1", "p2"} {
			checks = append(checks, &latchkeyv1.CheckRequest{
				Tenant: "acme", Subject: derek, Kind: pipelineKind, Action: latchkeyv1.Action_ACTION_UPDATE, ResourceId: id, MinRevision: rev,
			})
		}
		resp, err := lk.CheckBatch(ctx, connect.NewRequest(&latchkeyv1.CheckBatchRequest{Checks: checks}))
		if err != nil {
			t.Fatal(err)
		}
		return resp.Msg.GetResults()[0].GetAllowed(), resp.Msg.GetResults()[1].GetAllowed()
	}
	if p1, p2 := check(0); !p1 || !p2 {
		t.Fatal("derek may not update p1 and p2 before the delete")
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := postgres.PurgeResource(ctx, tx, "acme", pipelineKind, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if p1, p2 := check(rev); p1 || !p2 {
		t.Errorf("after the purge, p1 allowed %v, p2 allowed %v; want only p2", p1, p2)
	}

	// Starting without WithDBRole clears the role, and with it the right.
	if _, err := embedded.New(ctx, p.s, "filament", nobody{}); err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.PurgeResource(ctx, conn, "acme", pipelineKind, "p2"); err == nil {
		t.Error("the product purged after its role was removed from configuration")
	}
}
