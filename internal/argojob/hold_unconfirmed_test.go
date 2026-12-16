package argojob_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	kexec "k8s.io/client-go/util/exec"
	clockfake "k8s.io/utils/clock/testing"
)

func TestExplicitPatchBeforeFirstHoldObservation(t *testing.T) {
	f, _ := patchNative(t)
	clock := clockfake.NewFakeClock(f.config.Now())
	f.config.Now = clock.Now
	transport := f.pods.ExecFunc
	// The observer saw the authored command running before it failed. The
	// helper can enter its hold before the next observer pass publishes it.
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		return kexec.CodeExitError{Err: errors.New("hold owner not yet listening"), Code: 122}
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	f.pods.ExecFunc = transport
	page, err := e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: f.request.Hold.Step})
	p := publicerr.Classify(err)
	if err == nil || p.Reason() != "Hold is not confirmed yet." || p.Remedy() != "Wait for the hold: oberth run wait <run> --until held; then retry." || p.ID != "assist_patch" {
		t.Fatalf("early patch denied the preparing hold: %v", err)
	}
	if page.Patch != "" || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("unconfirmed hold exported or resumed", page, f.writes, f.dispatches)
	}
	clock.Step(15 * time.Second)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	page, err = e.RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: f.request.Hold.Step})
	if err != nil || page.Patch == "" || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("confirmed hold did not permit a read without resuming", page, err)
	}
}
