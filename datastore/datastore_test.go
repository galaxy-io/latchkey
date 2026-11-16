package datastore

import (
	"strings"
	"testing"
)

func TestValidTenantID(t *testing.T) {
	cases := map[string]bool{
		"aaaaaaaa-0000-0000-0000-000000000001": true,
		"org_01HXYZ7QK2M4N6P8R0S2T4V6W8":       true, // an identity provider's organization id
		"t-123":                                true,
		"Acme.Prod":                            true,
		strings.Repeat("x", 64):                true,
		"":                                     false,
		strings.Repeat("x", 65):                false,
		"has space":                            false,
		"a:b":                                  false, // would split the notification payload
		"instance":                             false, // names the instance in notifications
		"acme\n":                               false,
		"caf\u00e9":                            false,
	}
	for id, want := range cases {
		if got := ValidTenantID(id); got != want {
			t.Errorf("ValidTenantID(%q) = %v, want %v", id, got, want)
		}
	}
}
