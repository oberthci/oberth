package argojob

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
)

// A release or a rerun decides an attended hold in every state before the
// Workflow owns it as eligible; only an expiry there spends no assist.
func TestHoldPauseHonorsADecisionBeforeEligibility(t *testing.T) {
	for _, state := range []string{"receipt pending", "starting", "suspend conflict"} {
		for _, outcome := range []string{"release", "go-on", "failed rerun"} {
			t.Run(state+"/"+outcome, func(t *testing.T) { checkEarlyHoldDecision(t, state, outcome) })
		}
	}
}

func checkEarlyHoldDecision(t *testing.T, state, outcome string) {
	t.Helper()
	f := newPauseFixture(t, true)
	h := attendEarlyHold(t, f, state)
	f.listener.listened = false
	f.node("sibling", wf.NodeSucceeded, nil)
	receipt := holdTerminalResult{PodUID: h.PodUID, Generation: 1, Reason: reasonHoldReleased}
	if outcome == "failed rerun" {
		receipt.Reason, receipt.Outcome = "", "expired"
		receipt.Result = &model.HoldResult{Generation: 1, OperationID: "cycle-1", Outcome: "failed", ExitCode: 7}
	} else {
		if outcome == "go-on" {
			receipt.GoOn = true
			if err := f.e.markGoOn(t.Context(), f.native.w.DeepCopy(), h); err != nil {
				t.Fatal(err)
			}
		}
		// The server saves the release first; the helper acts on it later.
		h.Actionable, h.Reason = false, model.HoldReleasePendingReason
		f.pass(t, h)
	}
	h.State = "closed"
	f.pass(t, h)
	f.node("held", wf.NodeFailed, &receipt)
	for range 3 {
		f.pass(t)
	}
	switch outcome {
	case "release":
		f.requireEnded(t, reasonHoldReleased)
	case "failed rerun":
		f.requireEnded(t, reasonResumedFailed)
	default:
		if w := f.native.w; suspended(w) || w.Spec.Shutdown.Enabled() || w.Annotations[holdPauseAnnotation] != "" {
			t.Fatal("a go-on release did not let the run go on", w.Annotations)
		}
	}
}

// attendEarlyHold is one attended pass before the Workflow owns an eligible hold.
func attendEarlyHold(t *testing.T, f *pauseFixture, state string) model.LiveHold {
	t.Helper()
	h := heldHold(1)
	seen := heldPass{}
	live := f.native.w.DeepCopy()
	switch state {
	case "receipt pending":
		h.Actionable, h.Reason = false, reasonResumeFinish
		seen.receiptPending = []string{h.NodeID}
	case "starting":
		h.Actionable, h.Reason = false, "starting"
	case "suspend conflict":
		f.native.w.ResourceVersion += "1"
	}
	seen.holds = []model.LiveHold{h}
	err := f.e.steerHoldPause(t.Context(), f.t, live, seen)
	if (err != nil) != (state == "suspend conflict") || f.listener.asks != 1 {
		t.Fatal("the fixture did not attend the hold", err, f.listener.asks)
	}
	return h
}
