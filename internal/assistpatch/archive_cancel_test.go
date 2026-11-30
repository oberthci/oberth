package assistpatch

import (
	"context"
	"errors"
	"testing"
)

// Cancel during the inventory pass without depending on machine speed or timers.
type policyCancelContext struct {
	context.Context
	cancel context.CancelFunc
	checks int
}

func (c *policyCancelContext) Err() error {
	c.checks++
	if c.checks == 4 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestTrackedPolicyStopsOnCancellation(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &policyCancelContext{Context: parent, cancel: cancel}
	r := baseReader{ignores: map[string][]byte{".gitignore": []byte("build/\n")}}
	tree := map[string]int64{"build/a": 0100644, "build/b": 0100644, "build/c": 0100644, "build/d": 0100644}
	base, err := r.finish(ctx, tree)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("C tracked-policy scan ignored cancellation during inventory", err)
	}
	if ctx.checks != 4 || len(base.IgnoredTracked) != 0 || base.Files != nil || base.Ignores != nil {
		t.Fatal("canceled inventory kept working or returned a partial policy", ctx.checks, base)
	}
}
