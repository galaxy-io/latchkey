package datastore

import "testing"

func TestTenantID(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"aaaaaaaa-0000-0000-0000-000000000001", "aaaaaaaa-0000-0000-0000-000000000001", true},
		{"AAAAAAAA-0000-0000-0000-00000000000F", "aaaaaaaa-0000-0000-0000-00000000000f", true},
		{"{aaaaaaaa-0000-0000-0000-000000000001}", "aaaaaaaa-0000-0000-0000-000000000001", true},
		{"urn:uuid:aaaaaaaa-0000-0000-0000-000000000001", "aaaaaaaa-0000-0000-0000-000000000001", true},
		{"aaaaaaaa000000000000000000000001", "aaaaaaaa-0000-0000-0000-000000000001", true},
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
