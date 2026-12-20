package delivery

import (
	"context"
	"errors"
	"testing"
	"time"
)

type pendingCancellation struct {
	context.Context
	deadline time.Time
}

func (c pendingCancellation) Deadline() (time.Time, bool) { return c.deadline, true }

func TestDispatchWithPendingCancellation(t *testing.T) {
	ctx := pendingCancellation{t.Context(), time.Now()}
	k := client{request: func(context.Context, string, string, []byte) ([]byte, error) {
		t.Fatal("sent a request after its deadline")
		return nil, nil
	}}
	if _, err := k.call(ctx, "POST", "/test", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
