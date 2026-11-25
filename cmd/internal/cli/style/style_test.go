package style

import (
	"strings"
	"testing"
)

func TestTableRendersBoxed(t *testing.T) {
	t.Parallel()
	var p Painter
	text := p.Table([]Column{{Title: "Role", Role: RolePrimary}, {Title: "Revision", Role: RoleNumber}}, [][]string{
		{"Admin", "12"},
		{"Viewer", "3"},
	})
	want := "  ╭────────┬──────────╮\n" +
		"  │ Role   │ Revision │\n" +
		"  ├────────┼──────────┤\n" +
		"  │ Admin  │       12 │\n" +
		"  │ Viewer │        3 │\n" +
		"  ╰────────┴──────────╯\n"
	if text != want {
		t.Fatalf("table =\n%s\nwant\n%s", text, want)
	}
}

func TestGridRendersPlain(t *testing.T) {
	t.Parallel()
	var p Painter
	text := p.Grid(LayoutPlain, []Column{{Title: "Role"}, {Title: "Member"}}, [][]string{
		{"Admin", "user:derek"},
		{"Viewer", "group:everyone"},
	})
	want := "  Role       Member\n" +
		"  Admin      user:derek\n" +
		"  Viewer     group:everyone\n"
	if text != want {
		t.Fatalf("grid =\n%s\nwant\n%s", text, want)
	}
}

func TestStyledTableKeepsAlignment(t *testing.T) {
	t.Parallel()
	p := Styled(true)
	text := p.Table([]Column{{Title: "Role", Role: RolePrimary}, {Title: "Revision", Role: RoleNumber}}, [][]string{{"Admin", "12"}, {"V", "3"}})
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) != 6 {
		t.Fatalf("lines = %d", len(lines))
	}
	for index := 1; index < len(lines); index++ {
		if Width(lines[index]) != Width(lines[0]) {
			t.Fatalf("line %d width %d != %d:\n%q", index, Width(lines[index]), Width(lines[0]), text)
		}
	}
	if !strings.Contains(text, "\x1b[") {
		t.Fatalf("styled table has no styling:\n%q", text)
	}
}

func TestParseLayout(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]Layout{"": LayoutBoxed, "boxed": LayoutBoxed, "plain": LayoutPlain} {
		if got, err := ParseLayout(value); err != nil || got != want {
			t.Errorf("ParseLayout(%q) = %v, %v, want %v", value, got, err, want)
		}
	}
	if _, err := ParseLayout("fancy"); err == nil {
		t.Error("ParseLayout(fancy) succeeded")
	}
}
