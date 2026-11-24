package latchkey

import (
	"sync"
	"time"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// maxCachedDecisions bounds the decision cache and the revisions it tracks.
const maxCachedDecisions = 10_000

// decisionCache holds single-check decisions for a TTL. A decision made at
// an older revision than the newest one seen for its tenant, or at an older
// instance revision than the newest seen, is stale and never served. It holds
// at most maxCachedDecisions decisions and as many tenants' revisions, and
// drops everything when full.
type decisionCache struct {
	ttl time.Duration
	now func() time.Time

	mu        sync.Mutex
	decisions map[cacheKey]cached
	revisions map[string]uint64 // newest access revision seen, by tenant
	instance  uint64            // newest instance revision seen
}

type cacheKey struct {
	tenant  string
	subject string // type:id
	check   check
}

type cached struct {
	allowed  bool
	reason   latchkeyv1.DenyReason
	expires  time.Time
	revision uint64
	instance uint64
}

func newDecisionCache(ttl time.Duration, now func() time.Time) *decisionCache {
	return &decisionCache{ttl: ttl, now: now, decisions: map[cacheKey]cached{}, revisions: map[string]uint64{}}
}

func key(tenant string, s *latchkeyv1.Subject, c check) cacheKey {
	return cacheKey{tenant: tenant, subject: subjectString(s), check: c}
}

// get returns a fresh decision.
func (c *decisionCache) get(tenant string, s *latchkeyv1.Subject, ch check) (d cached, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := key(tenant, s, ch)
	d, found := c.decisions[k]
	if !found {
		return cached{}, false
	}
	if !c.now().Before(d.expires) || d.revision < c.revisions[tenant] || d.instance < c.instance {
		delete(c.decisions, k)
		return cached{}, false
	}
	return d, true
}

// seen records the revisions a response carried.
func (c *decisionCache) seen(tenant string, revision, instance uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, known := c.revisions[tenant]; !known && len(c.revisions) >= maxCachedDecisions {
		// Forgetting revisions would make stale decisions look fresh, so
		// they go too.
		clear(c.revisions)
		clear(c.decisions)
	}
	c.revisions[tenant] = max(c.revisions[tenant], revision)
	c.instance = max(c.instance, instance)
}

// put stores a decision made at the given revisions.
func (c *decisionCache) put(tenant string, s *latchkeyv1.Subject, ch check, allowed bool, reason latchkeyv1.DenyReason, revision, instance uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.decisions) >= maxCachedDecisions {
		clear(c.decisions)
	}
	c.decisions[key(tenant, s, ch)] = cached{allowed: allowed, reason: reason, expires: c.now().Add(c.ttl), revision: revision, instance: instance}
}

// len is how many decisions are held.
func (c *decisionCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.decisions)
}
