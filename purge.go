package latchkey

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// maxQueuedPurges bounds the purge queue. A purge that finds it full is
// dropped and logged: the binding it would have removed grants nothing,
// since resource ids are never reused.
const maxQueuedPurges = 1000

// purge is one deleted resource whose bindings Latchkey should drop.
type purge struct {
	tenant, kind, id string
}

// queuePurges queues the resources a successful delete removed.
func (ic *Interceptor) queuePurges(ctx context.Context, tenant string, deleted []check) {
	if ic.purges == nil {
		return
	}
	for _, c := range deleted {
		select {
		case ic.purges <- purge{tenant: tenant, kind: c.kind, id: c.id}:
		default:
			ic.logger().WarnContext(ctx, "latchkey purge queue full, dropping a purge", "tenant", tenant, "kind", c.kind, "resource", c.id)
		}
	}
}

// Run purges deleted resources until ctx ends, retrying each failure with
// backoff from 1 to 30 seconds, up to 10 attempts. A purge the server refuses
// for good, such as one the caller may not make, or that fails every attempt,
// is logged and dropped. Without WithPurger it
// returns at once.
func (ic *Interceptor) Run(ctx context.Context) {
	if ic.purges == nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case p := <-ic.purges:
			ic.purgeUntilDone(ctx, p)
		}
	}
}

// maxPurgeAttempts bounds the retries of one purge to a few minutes, so a
// purge that keeps failing cannot hold up the ones behind it.
const maxPurgeAttempts = 10

func (ic *Interceptor) purgeUntilDone(ctx context.Context, p purge) {
	wait := firstPushWait
	for attempt := 1; ; attempt++ {
		err := ic.purgeOnce(ctx, p)
		switch {
		case err == nil:
			return
		case needsAFix(err), errors.Is(err, errPurgerPanicked):
			ic.logger().ErrorContext(ctx, "latchkey purge refused, dropping it", "tenant", p.tenant, "kind", p.kind, "resource", p.id, "error", err)
			return
		case attempt == maxPurgeAttempts:
			ic.logger().ErrorContext(ctx, "latchkey purge kept failing, dropping it", "tenant", p.tenant, "kind", p.kind, "resource", p.id, "error", err)
			return
		}
		ic.logger().WarnContext(ctx, "latchkey purge failed, retrying", "tenant", p.tenant, "kind", p.kind, "resource", p.id, "error", err, "retry_in", wait)
		if !ic.sleep(ctx, wait) {
			return
		}
		wait = min(2*wait, longestPushWait)
	}
}

// errPurgerPanicked is a Purger that panicked. Run runs in its own
// goroutine, where a panic would end the product.
var errPurgerPanicked = errors.New("latchkey: the Purger panicked")

func (ic *Interceptor) purgeOnce(ctx context.Context, p purge) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: %v", errPurgerPanicked, r)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, pushAttemptTimeout)
	defer cancel()
	_, err = ic.opts.purger.PurgeResource(ctx, connect.NewRequest(&latchkeyv1.PurgeResourceRequest{
		Tenant: p.tenant, Kind: p.kind, ResourceId: p.id,
	}))
	return err
}
