package server

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/datastore/sqlite"
	"github.com/galaxy-io/latchkey/engine"
	"github.com/galaxy-io/latchkey/identity"
)

// loadSpy records the refs each directory write passes to Load, and whether
// a change ran before it.
type loadSpy struct {
	Store
	loads []datastore.DirectoryRefs
	late  bool
}

func (s *loadSpy) WriteDirectory(ctx context.Context, tenant string, actor datastore.Actor, fn func(datastore.DirectoryTx) error) (uint64, error) {
	return s.Store.WriteDirectory(ctx, tenant, actor, func(tx datastore.DirectoryTx) error {
		return fn(&spyTx{DirectoryTx: tx, spy: s})
	})
}

type spyTx struct {
	datastore.DirectoryTx
	spy     *loadSpy
	changed bool
}

func (t *spyTx) Load(ctx context.Context, refs datastore.DirectoryRefs) error {
	t.spy.loads = append(t.spy.loads, refs)
	t.spy.late = t.spy.late || t.changed
	return t.DirectoryTx.Load(ctx, refs)
}

func (t *spyTx) UpsertSubject(ctx context.Context, s datastore.SubjectSpec, active bool, v int64) (datastore.DirectoryOutcome, error) {
	t.changed = true
	return t.DirectoryTx.UpsertSubject(ctx, s, active, v)
}

// ApplyDirectoryChanges loads everything its changes touch, once, before
// the first change, so a batch costs a fixed number of statements.
func TestApplyDirectoryChangesLoadsFirst(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "latchkey.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	owner := engine.Subject{Type: engine.Service, ID: "management"}
	spy := &loadSpy{Store: store}
	s, err := New(t.Context(), spy, noCallers{}, Authority{DirectoryOwner: owner})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureTenant(t.Context(), "acme", nil, datastore.Actor{ID: "test"}); err != nil {
		t.Fatal(err)
	}
	ann := &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "ann"}
	bob := &latchkeyv1.Subject{Type: latchkeyv1.SubjectType_SUBJECT_TYPE_USER, Id: "bob"}
	req := &latchkeyv1.ApplyDirectoryChangesRequest{Tenant: "acme", Changes: []*latchkeyv1.DirectoryChange{
		{SourceVersion: 1, Change: &latchkeyv1.DirectoryChange_UpsertSubject{UpsertSubject: &latchkeyv1.SubjectRecord{Subject: ann, Active: true}}},
		{SourceVersion: 1, Change: &latchkeyv1.DirectoryChange_DeactivateSubject{DeactivateSubject: bob}},
		{SourceVersion: 1, Change: &latchkeyv1.DirectoryChange_UpsertGroup{UpsertGroup: &latchkeyv1.DirectoryGroup{ExternalId: "g1", Name: "Eng"}}},
		{SourceVersion: 1, Change: &latchkeyv1.DirectoryChange_DeleteGroup{DeleteGroup: "g2"}},
		{SourceVersion: 1, Change: &latchkeyv1.DirectoryChange_AddMember{AddMember: &latchkeyv1.GroupMemberChange{GroupExternalId: "g1", Subject: ann}}},
		{SourceVersion: 1, Change: &latchkeyv1.DirectoryChange_RemoveMember{RemoveMember: &latchkeyv1.GroupMemberChange{GroupExternalId: "g3", Subject: bob}}},
	}}
	ctx := context.WithValue(t.Context(), callerKey{}, identity.Caller{Subject: owner})
	if _, err := (directoryService{s}).ApplyDirectoryChanges(ctx, connect.NewRequest(req)); err != nil {
		t.Fatal(err)
	}
	if len(spy.loads) != 1 || spy.late {
		t.Fatalf("Load ran %d times, after a change %v, want once before any", len(spy.loads), spy.late)
	}
	refs := spy.loads[0]
	user := func(id string) engine.Subject { return engine.Subject{Type: engine.User, ID: id} }
	wantSubjects := []engine.Subject{user("ann"), user("bob")}
	wantGroups := []string{"g1", "g2"}
	wantMembers := []datastore.DirectoryMember{{Group: "g1", Subject: user("ann")}, {Group: "g3", Subject: user("bob")}}
	if !slices.Equal(refs.Subjects, wantSubjects) || !slices.Equal(refs.Groups, wantGroups) || !slices.Equal(refs.Members, wantMembers) {
		t.Errorf("Load refs = %+v, want subjects %v, groups %v, members %v", refs, wantSubjects, wantGroups, wantMembers)
	}
}
