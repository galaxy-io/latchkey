package server

import (
	"context"
	"log/slog"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

const (
	// jitQueue bounds the users waiting to be saved. A user that does not
	// fit is queued again on its next check.
	jitQueue = 1024
	// jitRemembered bounds the users remembered as saved. The least
	// recently queued are forgotten first.
	jitRemembered = 10_000
	// jitForget is how long a saved user is remembered. A saved user stays
	// unseen in the snapshot until its tenant next reloads, so without this
	// every check would save it again. Once forgotten, its next check saves
	// it once more, which changes nothing.
	jitForget = 10 * time.Minute
	// jitTimeout bounds one save.
	jitTimeout = 5 * time.Second
)

// jitUser is an unseen user a check allowed in, to save in its tenant.
type jitUser struct {
	tenant  string
	subject engine.Subject
}

// jitSaver saves just-in-time users off the request path. It remembers when
// it queued each user, for at most jitRemembered users and jitForget each,
// so a busy user is saved about once per jitForget rather than on every
// check. A failed save forgets the user, so its next check queues it again
// and users are saved once the database is back. Nothing runs in the
// background but run, which stops with its context.
type jitSaver struct {
	store  datastore.Writer
	queue  chan jitUser
	seen   *lru.Cache[jitUser, time.Time] // when each user was queued
	forget time.Duration
	// saved counts the users saved for the first time.
	saved metric.Int64Counter
}

func newJITSaver(store datastore.Writer, remembered int, forget time.Duration) *jitSaver {
	seen, err := lru.New[jitUser, time.Time](remembered)
	if err != nil {
		panic(err) // only for a size below 1, which is a programming error
	}
	return &jitSaver{store: store, queue: make(chan jitUser, jitQueue), seen: seen, forget: forget, saved: noop.Int64Counter{}}
}

// add queues u unless it was queued within forget. It never blocks. Two
// checks racing for the same user may both queue it, and saving twice is
// harmless.
func (j *jitSaver) add(u jitUser) {
	if at, ok := j.seen.Peek(u); ok && time.Since(at) < j.forget {
		return
	}
	j.seen.Add(u, time.Now())
	select {
	case j.queue <- u:
	default:
		j.seen.Remove(u) // full: the next check tries again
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
			saved, err := j.store.SaveJITSubject(saveCtx, u.tenant, u.subject)
			cancel()
			if err != nil {
				j.seen.Remove(u)
				if ctx.Err() == nil {
					slog.WarnContext(ctx, "saving a just-in-time user failed", "tenant", u.tenant, "subject", u.subject.String(), "error", err)
				}
				continue
			}
			// A user saved earlier stays unseen until its tenant next
			// reloads, so it is saved again from time to time.
			if saved {
				j.saved.Add(ctx, 1)
			}
		}
	}
}
