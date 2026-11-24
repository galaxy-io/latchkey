package latchkey

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// WrapStreamingHandler checks a stream before its handler sees the first
// message, and rechecks it while it is open.
func (ic *Interceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	if ic.mode == ModeOff {
		return next
	}
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		ctx, cancel := context.WithCancelCause(ctx)
		s := &stream{StreamingHandlerConn: conn, ic: ic, ctx: ctx, cancel: cancel, procedure: conn.Spec().Procedure}
		defer s.stop()
		if m := ic.methods[s.procedure]; m == nil || !readsMessage(m) {
			// Tenant checks need no message, so the handler starts only
			// once they pass.
			if err := s.check(nil); err != nil {
				return err
			}
		} else {
			s.atFirst = true
		}
		err := next(ctx, s)
		if closed := s.closed(); closed != nil {
			return closed
		}
		return err
	}
}

// readsMessage reports whether m's checks read the request, which only a
// server stream's may.
func readsMessage(m *method) bool {
	for _, r := range m.requirements {
		if r.id != nil || r.ifSet != nil || r.unlessSet != nil {
			return true
		}
	}
	return false
}

// stream checks on the first message when its checks read it.
type stream struct {
	connect.StreamingHandlerConn
	ic        *Interceptor
	ctx       context.Context
	cancel    context.CancelCauseFunc
	procedure string

	mu      sync.Mutex // guards atFirst and done
	atFirst bool
	done    chan struct{} // closed when the recheck goroutine ends; nil if none
}

// closed is why a recheck closed the stream, or nil while it is open.
func (s *stream) closed() error {
	var c *streamClosed
	if errors.As(context.Cause(s.ctx), &c) {
		return c.err
	}
	return nil
}

// Send refuses to send once a recheck closed the stream, so a handler that
// ignores its context still stops reaching the caller.
func (s *stream) Send(msg any) error {
	if err := s.closed(); err != nil {
		return err
	}
	return s.StreamingHandlerConn.Send(msg)
}

// streamClosed is why a recheck closed the stream.
type streamClosed struct{ err error }

func (e *streamClosed) Error() string { return e.err.Error() }

func (s *stream) Receive(msg any) error {
	if err := s.closed(); err != nil {
		return err
	}
	s.mu.Lock()
	first := s.atFirst
	s.atFirst = false
	s.mu.Unlock()
	err := s.StreamingHandlerConn.Receive(msg)
	if closed := s.closed(); closed != nil {
		// A read that was waiting when a recheck closed the stream.
		return closed
	}
	if err != nil || !first {
		return err
	}
	var m protoreflect.Message
	if pm, ok := msg.(proto.Message); ok {
		m = pm.ProtoReflect()
	}
	return s.check(m)
}

// check decides the stream and starts its rechecks.
func (s *stream) check(msg protoreflect.Message) error {
	d, err := s.ic.authorize(s.ctx, s.procedure, msg)
	s.ic.record(s.ctx, s.procedure, d, err)
	if s.ic.mode != ModeRemote {
		return nil
	}
	if err != nil {
		return err
	}
	if len(d.checks) > 0 {
		s.startRechecks(d)
	}
	return nil
}

// startRechecks rechecks d every interval until the stream ends. A definite
// deny closes the stream at once. A failed recheck is tried again at the next
// interval, and closes the stream if that fails too.
func (s *stream) startRechecks(d *decision) {
	done := make(chan struct{})
	s.mu.Lock()
	s.done = done
	s.mu.Unlock()
	s.ic.rechecks.Add(1)
	go func() {
		defer close(done)
		defer s.ic.rechecks.Add(-1)
		ticker := time.NewTicker(s.ic.opts.recheck)
		defer ticker.Stop()
		failed := false
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
			}
			err := s.ic.ask(s.ctx, d.tenant, d.subject, d.checks, false)
			switch {
			case err == nil:
				failed = false
				continue
			case s.ctx.Err() != nil:
				return
			case connect.CodeOf(err) == connect.CodePermissionDenied || failed:
				s.ic.record(s.ctx, s.procedure+" recheck", d, err)
				s.cancel(&streamClosed{err: err})
				return
			}
			failed = true
		}
	}()
}

// stop ends the rechecks and waits for them.
func (s *stream) stop() {
	s.cancel(nil)
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}
