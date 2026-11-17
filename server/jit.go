package server

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

const (
	// jitQueue bounds the users waiting to be saved. A user that does not
	// fit is queued again on its next check.
	jitQueue = 1024
	// jitTimeout bounds one save.
	jitTimeout = 5 * time.Second
)

// jitUser is an unseen user a check allowed in, to save in its tenant.
type jitUser struct {
	tenant  string
	subject engine.Subject
}

// jitSaver saves just-in-time users off the request path. A user is queued
// once. A failed save forgets the user, so its next check queues it again,
// and users are saved once the database is back.
type jitSaver struct {
	store datastore.Writer
	queue chan jitUser
	seen  sync.Map // jitUser: queued or saved
}

func newJITSaver(store datastore.Writer) *jitSaver {
	return &jitSaver{store: store, queue: make(chan jitUser, jitQueue)}
}

// add queues u unless it is already queued or saved. It never blocks.
func (j *jitSaver) add(u jitUser) {
	if _, seen := j.seen.LoadOrStore(u, struct{}{}); seen {
		return
	}
	select {
	case j.queue <- u:
	default:
		j.seen.Delete(u) // full: the next check tries again
	}
}

// run saves queued users until ctx ends.
func (j *jitSaver) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case u := <-j.queue:
			saveCtx, cancel := context.WithTimeout(ctx, jitTimeout)
			err := j.store.SaveJITSubject(saveCtx, u.tenant, u.subject)
			cancel()
			if err != nil {
				j.seen.Delete(u)
				if ctx.Err() == nil {
					slog.WarnContext(ctx, "saving a just-in-time user failed", "tenant", u.tenant, "subject", u.subject.String(), "error", err)
				}
			}
		}
	}
}
