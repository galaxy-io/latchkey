package server

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"connectrpc.com/connect"
)

// The reason counted is the code the client sees.
func TestReasonOf(t *testing.T) {
	for _, c := range []struct {
		err  error
		want connect.Code
	}{
		{connect.NewError(connect.CodeInvalidArgument, errors.New("bad")), connect.CodeInvalidArgument},
		{context.Canceled, connect.CodeCanceled},
		{fmt.Errorf("waiting: %w", context.DeadlineExceeded), connect.CodeDeadlineExceeded},
		{connect.NewError(connect.CodeUnavailable, fmt.Errorf("database: %w", context.Canceled)), connect.CodeUnavailable},
		{errors.New("plain"), connect.CodeUnknown},
	} {
		if got := reasonOf(c.err); got != c.want {
			t.Errorf("reasonOf(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}
