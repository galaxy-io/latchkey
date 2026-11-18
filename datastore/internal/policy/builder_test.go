package policy

import (
	"testing"

	"github.com/galaxy-io/latchkey/engine"
)

func TestMemberOfUnloadedGroupIsDropped(t *testing.T) {
	b := NewBuilder()
	b.Tenant("t1", 1)
	b.Group("t1", "g1", "data-eng", "manual", "")
	b.Member("t1", "g1", "user", "derek")
	b.Member("t1", "g-deleted", "user", "derek")
	got := b.Tenants["t1"].Memberships
	if len(got) != 1 || len(got[subject("derek")]) != 1 || got[subject("derek")][0] != "g1" {
		t.Errorf("memberships = %v, want only g1", got)
	}
}

func subject(id string) engine.Subject { return engine.Subject{Type: engine.User, ID: id} }
