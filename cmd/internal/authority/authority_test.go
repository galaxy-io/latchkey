package authority

import (
	"maps"
	"slices"
	"testing"

	"github.com/galaxy-io/latchkey/engine"
)

func TestFromEnv(t *testing.T) {
	t.Setenv("LATCHKEY_DOMAINS", "filament=service:system:serviceaccount:t-123:filament, alchemy=service:alchemy")
	t.Setenv("LATCHKEY_OPERATORS", "service:ops, service:management")
	a, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	wantOwners := map[string]engine.Subject{
		"filament": {Type: engine.Service, ID: "system:serviceaccount:t-123:filament"},
		"alchemy":  {Type: engine.Service, ID: "alchemy"},
	}
	if !maps.Equal(a.Owners, wantOwners) {
		t.Errorf("owners = %v, want %v", a.Owners, wantOwners)
	}
	wantOperators := []engine.Subject{{Type: engine.Service, ID: "ops"}, {Type: engine.Service, ID: "management"}}
	if !slices.Equal(a.Operators, wantOperators) {
		t.Errorf("operators = %v, want %v", a.Operators, wantOperators)
	}
}

func TestFromEnvEmpty(t *testing.T) {
	t.Setenv("LATCHKEY_DOMAINS", "")
	t.Setenv("LATCHKEY_OPERATORS", "")
	a, err := FromEnv()
	if err != nil || len(a.Owners) != 0 || len(a.Operators) != 0 {
		t.Errorf("FromEnv() = %v, %v; want nobody", a, err)
	}
}

func TestFromEnvRefuses(t *testing.T) {
	for name, env := range map[string][2]string{
		"no owner":         {"filament", ""},
		"owner not typed":  {"filament=filament", ""},
		"domain twice":     {"filament=service:a,filament=service:b", ""},
		"operator a group": {"", "group:ops"},
		"space in owner":   {"filament= service:filament", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("LATCHKEY_DOMAINS", env[0])
			t.Setenv("LATCHKEY_OPERATORS", env[1])
			if a, err := FromEnv(); err == nil {
				t.Errorf("FromEnv() = %v, want an error", a)
			}
		})
	}
}
