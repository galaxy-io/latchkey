package latchkey

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	latchkeyv1 "github.com/galaxy-io/latchkey/api/latchkey/v1"
)

// pathTo is a path to the named fields of m, one per step.
func pathTo(m protoreflect.ProtoMessage, names ...string) *fieldPath {
	p := &fieldPath{raw: names[len(names)-1]}
	desc := m.ProtoReflect().Descriptor()
	for _, name := range names {
		fd := desc.Fields().ByName(protoreflect.Name(name))
		p.steps = append(p.steps, pathStep{field: fd})
		desc = fd.Message()
	}
	return p
}

// if_set and unless_set follow protobuf presence: a field with explicit
// presence is set when present, even at its zero value, and any other field
// when it is not empty.
func TestPresence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		msg   protoreflect.ProtoMessage
		field string
		want  bool
	}{
		{"through an unset message", &latchkeyv1.CheckRequest{}, "subject.id", false},
		{"through a set message", &latchkeyv1.CheckRequest{Subject: &latchkeyv1.Subject{Id: "a"}}, "subject.id", true},
		{"oneof member set to empty", &latchkeyv1.Member{Member: &latchkeyv1.Member_GroupId{GroupId: ""}}, "group_id", true},
		{"oneof member unset", &latchkeyv1.Member{}, "group_id", false},
		{"message set but empty", &latchkeyv1.CheckRequest{Subject: &latchkeyv1.Subject{}}, "subject", true},
		{"empty string", &latchkeyv1.CheckRequest{}, "kind", false},
		{"string", &latchkeyv1.CheckRequest{Kind: "k"}, "kind", true},
		{"zero enum", &latchkeyv1.CheckRequest{}, "action", false},
		{"false", &latchkeyv1.CheckResponse{}, "allowed", false},
		{"zero number", &latchkeyv1.CheckRequest{}, "min_revision", false},
		{"empty list", &latchkeyv1.CheckBatchRequest{}, "checks", false},
		{"list", &latchkeyv1.CheckBatchRequest{Checks: []*latchkeyv1.CheckRequest{{}}}, "checks", true},
	} {
		if got := pathTo(tc.msg, strings.Split(tc.field, ".")...).present(tc.msg.ProtoReflect()); got != tc.want {
			t.Errorf("%s: present = %v, want %v", tc.name, got, tc.want)
		}
	}
}
