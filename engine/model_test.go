package engine_test

import (
	"testing"

	"github.com/galaxy-io/latchkey/engine"
)

func TestParseSubject(t *testing.T) {
	for in, want := range map[string]engine.Subject{
		"user:derek":       {Type: engine.User, ID: "derek"},
		"service:filament": {Type: engine.Service, ID: "filament"},
		"service:system:serviceaccount:t-123:filament": {Type: engine.Service, ID: "system:serviceaccount:t-123:filament"},
	} {
		got, err := engine.ParseSubject(in)
		if err != nil || got != want {
			t.Errorf("ParseSubject(%q) = %v, %v; want %v", in, got, err, want)
		}
		if got.String() != in {
			t.Errorf("ParseSubject(%q).String() = %q", in, got.String())
		}
	}
	for _, in := range []string{"", "derek", "user:", ":derek", "group:eng", "User:derek", "user:derek ", " user:derek"} {
		if got, err := engine.ParseSubject(in); err == nil {
			t.Errorf("ParseSubject(%q) = %v, want an error", in, got)
		}
	}
}
