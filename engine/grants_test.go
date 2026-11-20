package engine_test

import (
	"slices"
	"testing"

	"github.com/galaxy-io/latchkey/engine"
)

// A built-in role's grants are what it holds on the live kinds: never a
// retired kind, and only Admin on admin-only and latchkey kinds.
func TestGrants(t *testing.T) {
	kinds := map[string]engine.Kind{
		"f.pipeline": {Name: "f.pipeline", Actions: []engine.Action{engine.Read, engine.Update}},
		"f.host":     {Name: "f.host", Actions: []engine.Action{engine.Read}, AdminOnly: true},
		"f.old":      {Name: "f.old", Actions: []engine.Action{engine.Read}, Retired: true},
		"latchkey.x": {Name: "latchkey.x", Actions: []engine.Action{engine.Read}},
	}
	p := func(kind string, a engine.Action) engine.Permission {
		return engine.Permission{KindPattern: kind, Action: a}
	}
	for role, want := range map[string][]engine.Permission{
		engine.AdminRoleID:   {p("f.host", engine.Read), p("f.pipeline", engine.Read), p("f.pipeline", engine.Update), p("latchkey.x", engine.Read)},
		engine.CreatorRoleID: {p("f.pipeline", engine.Read), p("f.pipeline", engine.Update)},
		engine.ViewerRoleID:  {p("f.pipeline", engine.Read)},
	} {
		if got := engine.BuiltinRoles[role].Grants(kinds); !slices.Equal(got, want) {
			t.Errorf("%s grants %v, want %v", engine.BuiltinRoles[role].Name, got, want)
		}
	}
	custom := engine.Role{ID: "c", Permissions: []engine.Permission{p("f.*", engine.Update), p("f.host", engine.Read)}}
	if got := custom.Grants(kinds); !slices.Equal(got, []engine.Permission{p("f.pipeline", engine.Update)}) {
		t.Errorf("custom grants %v", got)
	}
}
