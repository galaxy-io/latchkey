package write

import (
	"context"
	"testing"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// jitQueries records whether a just-in-time save took the tenant's lock.
// Any other query panics through the nil Queries it embeds.
type jitQueries struct {
	Queries
	exists   bool
	locked   bool
	inserted bool
}

func (q *jitQueries) GetSubject(context.Context, string, engine.Subject) (datastore.Subject, bool, error) {
	return datastore.Subject{}, q.exists, nil
}

func (q *jitQueries) LockTenant(context.Context, string) (int64, bool, error) {
	q.locked = true
	return 1, true, nil
}

func (q *jitQueries) InsertSubject(context.Context, string, datastore.Subject) (bool, error) {
	q.inserted = true
	return true, nil
}

// Saving a user that already exists takes no lock and writes nothing, so a
// busy user's repeated saves never queue behind the tenant's writes.
func TestSaveJITSubjectSkipsTheLockForExistingUsers(t *testing.T) {
	user := engine.Subject{Type: engine.User, ID: "carol"}

	existing := &jitQueries{exists: true}
	if saved, err := saveJITSubject(t.Context(), existing, "acme", user); err != nil || saved {
		t.Fatalf("an existing user: saved %v, err %v; want not saved", saved, err)
	}
	if existing.locked || existing.inserted {
		t.Errorf("an existing user: locked %v, inserted %v; want neither", existing.locked, existing.inserted)
	}

	fresh := &jitQueries{}
	if saved, err := saveJITSubject(t.Context(), fresh, "acme", user); err != nil || !saved {
		t.Fatalf("a new user: saved %v, err %v; want saved", saved, err)
	}
	if !fresh.locked || !fresh.inserted {
		t.Errorf("a new user: locked %v, inserted %v; want both", fresh.locked, fresh.inserted)
	}
}
