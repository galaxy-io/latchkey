// Package latchkeytest helps a product test its Latchkey integration: an
// in-memory Engine to authorize against, and AssertMuxCovered to catch a
// service mounted without being registered.
package latchkeytest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/galaxy-io/latchkey"
)

// probeContentType is a content type no Connect handler accepts. Connect
// answers it with 415 before any interceptor or handler runs.
const probeContentType = "application/x-latchkeytest-probe"

// AssertMuxCovered fails t when mux serves a Connect procedure reg does not
// know, as when a service is mounted without being registered. It probes
// every method of every service linked into the binary with a request whose
// content type Connect refuses before any interceptor or handler runs, so no
// handler runs, and answers it with 415. It checks registration only, not that each handler was
// mounted with the interceptor's HandlerOption. It fails when it finds no
// procedure at all, as behind middleware that answers first. ignore names
// services mounted on purpose without Latchkey, such as
// grpc.health.v1.Health.
func AssertMuxCovered(t testing.TB, mux http.Handler, reg *latchkey.Registration, ignore ...protoreflect.FullName) {
	t.Helper()
	known := reg.Procedures()
	found := false
	protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool {
		services := f.Services()
		for i := range services.Len() {
			s := services.Get(i)
			if slices.Contains(ignore, s.FullName()) {
				continue
			}
			methods := s.Methods()
			for j := range methods.Len() {
				procedure := "/" + string(s.FullName()) + "/" + string(methods.Get(j).Name())
				if !mounted(mux, procedure) {
					continue
				}
				found = true
				if slices.Contains(known, procedure) {
					continue
				}
				t.Errorf("%s is mounted, but its service is not registered with Latchkey", strings.TrimPrefix(procedure, "/"))
			}
		}
		return true
	})
	if !found {
		t.Errorf("the mux serves no Connect procedure. Pass the mux itself, not one behind middleware that answers first")
	}
}

// mounted reports whether a Connect handler serves procedure: it answers
// the probe with 415, so a catch-all such as an SPA at / does not count.
func mounted(mux http.Handler, procedure string) bool {
	req := httptest.NewRequest(http.MethodPost, procedure, strings.NewReader("{}"))
	// HTTP/2, since Connect answers a bidirectional stream over HTTP/1 with
	// 505 before it reads the content type.
	req.Proto, req.ProtoMajor, req.ProtoMinor = "HTTP/2.0", 2, 0
	req.Header.Set("Content-Type", probeContentType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec.Code == http.StatusUnsupportedMediaType
}
