package ui

import (
	"maps"
	"strings"
	"testing"
)

func TestProductURLsFromEnv(t *testing.T) {
	env := map[string]string{
		"GALAXY_ALCHEMY_URL":  "https://alchemy.example.com/",
		"GALAXY_FILAMENT_URL": "https://galaxy.example.com/ingest",
		"GALAXY_LATCHKEY_URL": "https://latchkey.example.com",
		"GALAXY_OTHER_URL":    "https://other.example.com",
	}
	got, err := ProductURLsFromEnv(func(name string) string { return env[name] })
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"alchemy":  "https://alchemy.example.com",
		"filament": "https://galaxy.example.com/ingest",
		"latchkey": "https://latchkey.example.com",
	}
	if !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got, err := ProductURLsFromEnv(func(string) string { return "" }); err != nil || len(got) != 0 {
		t.Errorf("unset: got %v, %v, want no products", got, err)
	}
}

func TestProductURLsFromEnvRejects(t *testing.T) {
	for _, input := range []string{
		"latchkey.example.com",
		"/admin",
		"ftp://latchkey.example.com",
		"javascript:alert(1)",
		"https://latchkey.example.com?x=1",
		"https://latchkey.example.com#x",
		"https://user@latchkey.example.com",
		"https://",
	} {
		t.Run(input, func(t *testing.T) {
			got, err := ProductURLsFromEnv(func(name string) string {
				if name == "GALAXY_LATCHKEY_URL" {
					return input
				}
				return ""
			})
			if err == nil {
				t.Errorf("got %v, want an error", got)
			} else if !strings.HasPrefix(err.Error(), "GALAXY_LATCHKEY_URL: ") {
				t.Errorf("error %q does not name the variable", err)
			}
		})
	}
}

// Every invalid variable is reported at once.
func TestProductURLsFromEnvNamesEveryProblem(t *testing.T) {
	env := map[string]string{"GALAXY_ALCHEMY_URL": "alchemy", "GALAXY_FILAMENT_URL": "filament", "GALAXY_LATCHKEY_URL": "https://latchkey.example.com"}
	_, err := ProductURLsFromEnv(func(name string) string { return env[name] })
	if err == nil || !strings.Contains(err.Error(), "GALAXY_ALCHEMY_URL: ") || !strings.Contains(err.Error(), "; GALAXY_FILAMENT_URL: ") {
		t.Errorf("err = %v, want both invalid variables named", err)
	}
}

// The runtime config cannot close its script element, whatever it holds.
func TestRenderIndexEscapes(t *testing.T) {
	got, err := renderIndex([]byte("<head></head>"), Config{ProductURLs: map[string]string{"filament": "</script><script>x()</script>"}})
	if err != nil {
		t.Fatal(err)
	}
	want := `<head><script type="application/json" id="latchkey-runtime-config">` +
		`{"products":{"filament":"\u003c/script\u003e\u003cscript\u003ex()\u003c/script\u003e"}}</script></head>`
	if string(got) != want {
		t.Errorf("renderIndex = %s, want %s", got, want)
	}
}
