package argojob

import (
	"context"
	"fmt"
	"testing"
	"time"

	utilexec "k8s.io/client-go/util/exec"
)

// ClockedHoldTransport uses the real helper parser, owner and Unix socket.
func ClockedHoldTransport(t *testing.T, uid string) (func(context.Context, ExecRequest) error, func(time.Duration)) {
	r, clock := testHoldRuntime(t)
	original := r.env
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_TTL" {
			return "180"
		}
		if key == "OBERTH_HOLD_POD_UID" {
			return uid
		}
		return original(key)
	}
	startTestHoldOwner(t, r)
	return func(ctx context.Context, q ExecRequest) error {
		code := r.dispatch(ctx, q.Command[1:], HoldIO{In: q.In, Out: q.Out, Err: q.Err})
		if code != 0 {
			return utilexec.CodeExitError{Code: code, Err: fmt.Errorf("helper exit %d", code)}
		}
		return nil
	}, clock.advance
}
