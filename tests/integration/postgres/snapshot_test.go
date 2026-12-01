//go:build integration

package postgres_test

import (
	_ "embed"
	"testing"

	"github.com/galaxy-io/latchkey/datastore/storetest"
)

//go:embed testdata/worked_example.sql
var workedExample string

// Seeded as latchkey_owner, read back as latchkey_app, so the test also
// proves the runtime role can read every table the snapshot needs.
func TestWorkedExample(t *testing.T) {
	t.Parallel()
	db := database(t, migratedTemplate)
	if err := exec(t.Context(), ownerDSN(db), workedExample); err != nil {
		t.Fatal(err)
	}
	storetest.WorkedExample(t, open(t, appDSN(db)))
}
