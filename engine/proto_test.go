package engine_test

import (
	"testing"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
	"github.com/galaxy-io/latchkey/engine"
)

// The server converts deny reasons by number, so each must match the proto.
func TestDenyReasonsMatchProto(t *testing.T) {
	for got, want := range map[engine.DenyReason]latchkeyv1.DenyReason{
		engine.NotDenied:               latchkeyv1.DenyReason_DENY_REASON_UNSPECIFIED,
		engine.NoBinding:               latchkeyv1.DenyReason_DENY_REASON_NO_BINDING,
		engine.SubjectUnknown:          latchkeyv1.DenyReason_DENY_REASON_SUBJECT_UNKNOWN,
		engine.SubjectInactive:         latchkeyv1.DenyReason_DENY_REASON_SUBJECT_INACTIVE,
		engine.RevisionTimeout:         latchkeyv1.DenyReason_DENY_REASON_REVISION_TIMEOUT,
		engine.ImpersonationNotAllowed: latchkeyv1.DenyReason_DENY_REASON_IMPERSONATION_NOT_ALLOWED,
		engine.TenantNotProvisioned:    latchkeyv1.DenyReason_DENY_REASON_TENANT_NOT_PROVISIONED,
		engine.KindRetired:             latchkeyv1.DenyReason_DENY_REASON_KIND_RETIRED,
	} {
		if latchkeyv1.DenyReason(got) != want {
			t.Errorf("%v = %d, want %d (%v)", got, got, want, want)
		}
	}
	if n := len(latchkeyv1.DenyReason_name); n != 8 {
		t.Errorf("proto has %d deny reasons; add the new one to the engine and this test", n)
	}
}
