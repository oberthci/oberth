package argojob_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
)

func TestInterruptedSiblingProbeReadActionAgreement(t *testing.T) {
	f := armedProbeFixture(t, 2)
	f.pods.ExecFunc = actionableTransport(f, 1)
	other := f.config.Pods.(heldSiblings).second
	e := newTestExecutor(t, f.config)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport := f.pods.ExecFunc
	probes := 0
	f.pods.ExecFunc = func(probe context.Context, q argojob.ExecRequest) error {
		if q.Pod == other.Name {
			probes++
			if probes == 1 {
				cancel()
				return probe.Err()
			}
			return errors.New("sibling transport failed")
		}
		return transport(probe, q)
	}
	compositionOK(t, e.DiscoverHoldForTest(ctx, ctx, f.request.Binding, string(other.UID)))
	if probes != 1 || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("first sibling probe was not interrupted", probes, ctx.Err())
	}
	checkInterruptedSiblingAgreement(t, f, e)
	before := probes
	// An exhausted later batch must retain the interrupted first probe's meaning.
	compositionOK(t, e.DiscoverHoldForTest(t.Context(), ctx, f.request.Binding, string(other.UID)))
	if probes != before {
		t.Fatal("exhausted batch started another probe", probes, before)
	}
	checkInterruptedSiblingAgreement(t, f, e)
	compositionOK(t, e.DiscoverHoldForTest(t.Context(), t.Context(), f.request.Binding, string(other.UID)))
	checkInterruptedSiblingAgreement(t, f, e)
}

func checkInterruptedSiblingAgreement(t *testing.T, f *liveResumeFixture, e *argojob.Executor) {
	t.Helper()
	h := e.ObservedHoldAvailabilityForTest(t.Context(), f.request.Binding, f.request.Hold)
	accepted := false
	_, err := e.HoldExec(t.Context(), argojob.HoldExecRequest{
		Binding: f.request.Binding, Hold: f.request.Hold, Command: []string{"true"},
		BeforeExec: func(context.Context) error { accepted = true; return nil },
	})
	if !h.Actionable || !accepted || err != nil {
		t.Fatalf("read actionable=%t reason=%q detail=%q; action accepted=%t error=%v", h.Actionable, h.Reason, h.Detail, accepted, err)
	}
}
