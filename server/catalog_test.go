package server

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// observabilityDoc is the page whose table lists the server's metrics.
const observabilityDoc = "../docs/pages/guides/deployment/observability.mdx"

// The docs table lists exactly the metrics the catalog declares, each with
// the attributes it is split by, so the page operators build alerts from
// cannot drift from the code.
func TestDocsListTheCatalog(t *testing.T) {
	page, err := os.ReadFile(observabilityDoc)
	if err != nil {
		t.Fatal(err)
	}
	code := regexp.MustCompile("`([^`]+)`")
	documented := map[string]string{} // metric name to its attributes cell
	for _, line := range strings.Split(string(page), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) != 5 || !strings.HasPrefix(strings.TrimSpace(cells[1]), "`latchkey.server.") {
			continue
		}
		documented[strings.Trim(strings.TrimSpace(cells[1]), "`")] = cells[3]
	}
	for _, d := range catalog {
		cell, ok := documented[d.name]
		if !ok {
			t.Errorf("%s is not in the table in %s", d.name, observabilityDoc)
			continue
		}
		delete(documented, d.name)
		var keys []string
		for _, m := range code.FindAllStringSubmatch(cell, -1) {
			keys = append(keys, m[1])
		}
		for _, attr := range d.attributes {
			if !slices.Contains(keys, attr) {
				t.Errorf("the docs row for %s does not list its attribute %s", d.name, attr)
			}
		}
		if len(d.attributes) == 0 && strings.TrimSpace(cell) != "None" {
			t.Errorf("the docs row for %s lists attributes %q, and it has none", d.name, strings.TrimSpace(cell))
		}
	}
	for name := range documented {
		t.Errorf("%s is in the docs table and not in the catalog", name)
	}
}

// Every metric says what it is, in what unit, under a name of its own.
func TestCatalogIsComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range catalog {
		if !strings.HasPrefix(d.name, "latchkey.server.") || d.unit == "" || d.help == "" {
			t.Errorf("%+v needs a latchkey.server name, a unit and a description", d)
		}
		if seen[d.name] {
			t.Errorf("%s is declared twice", d.name)
		}
		seen[d.name] = true
	}
}
