package postgres

import (
	"strings"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
)

// Only a write's payloads parse. Any role can notify the channel, so
// everything else is dropped.
func TestParseNotification(t *testing.T) {
	t.Parallel()
	valid := map[string]datastore.Notification{
		"acme:7":                       {Tenant: "acme", Revision: 7},
		"a.b-c_d:7":                    {Tenant: "a.b-c_d", Revision: 7},
		"instance:7":                   {Revision: 7},
		"acme:18446744073709551615":    {Tenant: "acme", Revision: 1<<64 - 1},
		strings.Repeat("a", 64) + ":1": {Tenant: strings.Repeat("a", 64), Revision: 1},
	}
	for payload, want := range valid {
		if got, ok := parseNotification(payload); !ok || got != want {
			t.Errorf("parseNotification(%q) = %+v, %v, want %+v", payload, got, ok, want)
		}
	}
	for _, payload := range []string{
		"", "acme", "acme:", ":7", "acme:-1", "acme:+7", "acme:1.5", "acme:7 ", "acme:7:8", "instance:x",
		"Not A Tenant:7", "acme\n:7", "acme:18446744073709551616", strings.Repeat("a", 65) + ":1",
	} {
		if got, ok := parseNotification(payload); ok {
			t.Errorf("parseNotification(%q) = %+v, want it dropped", payload, got)
		}
	}
}
