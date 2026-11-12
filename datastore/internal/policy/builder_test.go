package policy

import (
	"testing"

	"github.com/galaxy-io/latchkey/engine"
)

func TestTenantID(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"aaaaaaaa-0000-0000-0000-000000000001", "aaaaaaaa-0000-0000-0000-000000000001", true},
		{"AAAAAAAA-0000-0000-0000-00000000000F", "aaaaaaaa-0000-0000-0000-00000000000f", true},
		{"{aaaaaaaa-0000-0000-0000-000000000001}", "aaaaaaaa-0000-0000-0000-000000000001", true},
		{"", "", false},
		{"acme", "", false},
		{"aaaaaaaa0000-0000-0000-0000000000001", "", false},
		{"gaaaaaaa-0000-0000-0000-000000000001", "", false},
	}
	for _, c := range cases {
		got, ok := TenantID(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("TenantID(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestMemberOfUnloadedGroupIsDropped(t *testing.T) {
	b := NewBuilder()
	b.Tenant("t1", 1)
	b.Group("t1", "g1", "data-eng", false)
	b.Member("t1", "g1", "user", "derek")
	b.Member("t1", "g-deleted", "user", "derek")
	got := b.Tenants["t1"].Memberships
	if len(got) != 1 || len(got[subject("derek")]) != 1 || got[subject("derek")][0] != "g1" {
		t.Errorf("memberships = %v, want only g1", got)
	}
}

func subject(id string) engine.Subject { return engine.Subject{Type: engine.User, ID: id} }
