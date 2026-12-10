package server

// desc declares one metric: its name, its unit, what it means and the
// attributes it is split by. buckets are a histogram's boundaries.
type desc struct {
	name, unit, help string
	buckets          []float64
	attributes       []string
}

// Attribute keys. No attribute takes a value a caller chooses freely, so
// the series stay bounded: kinds are registered ones, callers are
// configured ones, and nothing is per tenant.
const (
	attrKind    = "kind"
	attrAction  = "action"
	attrAllowed = "allowed"
	attrCaller  = "caller"
	attrReason  = "reason"
	attrScope   = "scope"
	attrSource  = "source"
)

// Values of attrSource: what found a change made through another replica.
// Almost every one should arrive by notification. Those found by poll or
// resync were not delivered.
const (
	sourceNotify = "notify"
	sourcePoll   = "poll"
	sourceResync = "resync"
)

// Values of attrCaller for callers the error counter does not name: anyone
// who is not a configured owner or operator, and a request that did not
// authenticate.
const (
	callerOther           = "other"
	callerUnauthenticated = "unauthenticated"
)

// Denies counted as errors. Every other attrReason is a Connect code.
const (
	// reasonRevisionTimeout is a call denied because the revisions it asked
	// for never arrived. It has no validated kind to count a decision by.
	reasonRevisionTimeout = "revision_timeout"
	// reasonTenantNotProvisioned is a call denied because its tenant does not
	// exist. Its decisions are counted too, and this shows the misconfigured
	// product.
	reasonTenantNotProvisioned = "tenant_not_provisioned"
)

// Histogram boundaries, in seconds. A check is answered from memory, and a
// reload reads the database.
var (
	checkBuckets  = []float64{0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5}
	reloadBuckets = []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
)

// Every metric the server records is declared here, once. The table in
// docs/pages/guides/deployment/observability.mdx lists the same metrics,
// and a test keeps the two in step.
var (
	checkDuration = desc{
		name: "latchkey.server.check.duration", unit: "s", buckets: checkBuckets,
		help: "Time a Check or CheckBatch call took in its handler, once authenticated and admitted.",
	}
	checkDecisions = desc{
		name: "latchkey.server.check.decisions", unit: "{decision}",
		help:       "Decisions made.",
		attributes: []string{attrKind, attrAction, attrAllowed},
	}
	checkErrors = desc{
		name: "latchkey.server.check.errors", unit: "{call}",
		help:       "Check and CheckBatch calls that failed, or that denied because a requested revision never arrived or the tenant is not provisioned.",
		attributes: []string{attrCaller, attrReason},
	}
	reloadDuration = desc{
		name: "latchkey.server.snapshot.reload.duration", unit: "s", buckets: reloadBuckets,
		help:       "Time a snapshot load from the database took.",
		attributes: []string{attrScope},
	}
	snapshotChanges = desc{
		name: "latchkey.server.snapshot.changes", unit: "{change}",
		help:       "Changes made through other replicas that this one picked up.",
		attributes: []string{attrSource},
	}
	snapshotAge = desc{
		name: "latchkey.server.snapshot.age", unit: "s",
		help: "Time since the least recently confirmed tenant was confirmed against the database.",
	}
	snapshotTenants = desc{
		name: "latchkey.server.snapshot.tenants", unit: "{tenant}",
		help: "Tenants the snapshot holds.",
	}
	jitSubjects = desc{
		name: "latchkey.server.jit.subjects", unit: "{user}",
		help: "Just-in-time users saved for the first time.",
	}
)

// catalog is every metric declared above.
var catalog = []desc{
	checkDuration, checkDecisions, checkErrors,
	reloadDuration, snapshotChanges, snapshotAge, snapshotTenants,
	jitSubjects,
}
