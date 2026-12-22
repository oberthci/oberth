package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
)

type finalReceiptCase struct {
	name, outcome, reason, want string
	choice, acknowledged        bool
}

func TestHoldPauseWaitsForFinalReceipt(t *testing.T) {
	for _, tc := range []finalReceiptCase{
		{name: "go-on", reason: reasonHoldReleased, choice: true, acknowledged: true},
		{name: "release after failed dispatch", reason: reasonHoldReleased, choice: true, want: reasonHoldReleased},
		{name: "expiry", outcome: "expired", want: reasonHoldExpired},
		{name: "settled without receipt", want: reasonHoldUnfixed},
	} {
		t.Run(tc.name+"/together", func(t *testing.T) { checkHoldFinalReceipt(t, tc, false) })
		t.Run(tc.name+"/late", func(t *testing.T) { checkHoldFinalReceipt(t, tc, true) })
	}
}

func checkHoldFinalReceipt(t *testing.T, tc finalReceiptCase, late bool) {
	t.Helper()
	f := newPauseFixture(t, true)
	f.pass(t, heldHold(1))
	if tc.choice {
		f.native.w.Annotations[holdGoOnAnnotation] = `[{"node":"held","uid":"pod-held","generation":1}]`
	}
	f.node("sibling", wf.NodeSucceeded, nil)
	if late {
		f.node("held", wf.NodeFailed, nil)
		n := f.native.w.Status.Nodes["held"]
		n.Outputs, n.TaskResultSynced = &wf.Outputs{ExitCode: new("7")}, new(false)
		f.native.w.Status.Nodes["held"] = n
		f.pass(t)
		f.requirePaused(t, `[{"node":"held","uid":"pod-held"}]`)
		n.TaskResultSynced = new(true)
		f.native.w.Status.Nodes["held"] = n
	}
	var receipt *holdTerminalResult
	if tc.reason != "" || tc.outcome != "" {
		receipt = &holdTerminalResult{PodUID: "pod-held", Generation: 1, GoOn: tc.acknowledged, Reason: tc.reason, Outcome: tc.outcome}
	}
	f.node("held", wf.NodeFailed, receipt)
	f.pass(t)
	if tc.want != "" {
		f.requireEnded(t, tc.want)
	} else if w := f.native.w; suspended(w) || w.Spec.Shutdown.Enabled() || w.Annotations[holdPauseAnnotation] != "" {
		t.Fatal("verified go-on did not lift the pause", w.Annotations)
	}
}

func TestHoldPauseTakesSiblingDiscoveredAfterWaitEnds(t *testing.T) {
	for _, first := range []string{"held", "sibling"} {
		for _, outcome := range []string{"pass", "go-on", "release"} {
			t.Run(first+"/"+outcome, func(t *testing.T) { checkHoldSiblingAfterWait(t, first, outcome) })
		}
	}
}

func checkHoldSiblingAfterWait(t *testing.T, first, outcome string) {
	t.Helper()
	f := newPauseFixture(t, true)
	a, b := heldHold(1), heldHold(1)
	b.Step, b.NodeID, b.PodUID = "sibling", "sibling", "pod-sibling"
	if first == b.NodeID {
		a, b = b, a
	}
	deferred := b
	deferred.AvailabilityUnknown, deferred.Actionable = true, false
	f.pass(t, a, deferred)
	f.listener.listened = false
	f.node(a.NodeID, wf.NodeSucceeded, nil)
	f.pass(t, deferred)
	if !suspended(f.native.w) {
		t.Fatal("pause lifted before its overlapping sibling could be checked")
	}
	pending := b
	holdAvailability(&pending, inPodNativeReceipts(f.native.w, nil, []model.LiveHold{b}, nil))
	if !pending.ResumePending() {
		t.Fatal("fixture did not produce the receipt refusal", pending.Reason)
	}
	f.pass(t, pending)
	if !suspended(f.native.w) || len(pausedNodes(f.native.w.Annotations)) != 1 {
		t.Fatal("the pending sibling must stay fenced while eligibility settles", f.native.w.Annotations)
	}
	f.pass(t, b)
	if len(pausedNodes(f.native.w.Annotations)) != 2 || f.listener.asks != 1 {
		t.Fatal("the first waiter did not cover both siblings", f.native.w.Annotations, f.listener.asks)
	}
	finishHoldSibling(t, f, b, outcome)
	f.pass(t)
	if outcome == "release" {
		f.requireFailure(t, reasonHoldReleased)
	} else if suspended(f.native.w) || f.native.w.Spec.Shutdown.Enabled() {
		t.Fatal("completed sibling blocked continuation", f.native.w.Annotations)
	}
}

func finishHoldSibling(t *testing.T, f *pauseFixture, b model.LiveHold, outcome string) {
	t.Helper()
	switch outcome {
	case "pass":
		f.node(b.NodeID, wf.NodeSucceeded, nil)
	case "go-on", "release":
		goOn := outcome == "go-on"
		if goOn {
			if err := f.e.markGoOn(t.Context(), f.native.w, b); err != nil {
				t.Fatal(err)
			}
		}
		f.node(b.NodeID, wf.NodeFailed, &holdTerminalResult{PodUID: b.PodUID, Generation: 1, Reason: reasonHoldReleased, GoOn: goOn})
	}
}

func TestHoldPauseIgnoresReadyDaemonWhenDraining(t *testing.T) {
	for _, reason := range []string{reasonHoldReleased, reasonHoldExpired} {
		t.Run(reason, func(t *testing.T) {
			f := newPauseFixture(t, true)
			f.pass(t, heldHold(1))
			n := f.native.w.Status.Nodes["sibling"]
			n.Daemoned = new(true)
			f.native.w.Status.Nodes["sibling"] = n
			r := holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: reason}
			if reason == reasonHoldExpired {
				r.Outcome = "expired"
			}
			f.node("held", wf.NodeFailed, &r)
			f.pass(t)
			f.requireEnded(t, reason)
		})
	}
}

func TestHoldPauseUsesActualFinalRerunOutcome(t *testing.T) {
	for _, rehold := range []bool{false, true} {
		f := newPauseFixture(t, true)
		f.pass(t, heldHold(1))
		f.node("sibling", wf.NodeSucceeded, nil)
		runtime, clock := testHoldCommandRuntime(t)
		config, err := runtime.configuration()
		if err != nil {
			t.Fatal(err)
		}
		config.uid = "pod-held"
		o := newHoldOwner(t.Context(), runtime, config, 7)
		o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: config.uid, Generation: 1, OperationID: "readiness", Op: "offer"})
		if !rehold {
			clock.advance(time.Hour)
		}
		ended := o.finishAuthored(t.Context(), holdCommandResult{
			code: 7, request: holdRequest{Generation: 1, OperationID: "cycle-1"},
		})
		if ended == rehold {
			t.Fatal("unexpected helper transition", ended)
		}
		want := reasonResumedFailed
		if rehold {
			clock.advance(time.Hour)
			o.end(nil, "window ended")
			want = reasonHoldExpired
		}
		receipt := o.terminalResultLocked()
		if receipt.Outcome != "expired" || receipt.Result == nil {
			t.Fatal("helper did not produce both a failure receipt and an expired window", receipt)
		}
		f.node("held", wf.NodeFailed, &receipt)
		f.pass(t)
		f.requireEnded(t, want)
	}
}

func TestHoldPauseKeepsAttendedMemberAfterConflict(t *testing.T) {
	f := newPauseFixture(t, true)
	stale := f.native.w.DeepCopy()
	f.native.w.ResourceVersion = "2"
	if err := f.e.steerHoldPause(t.Context(), f.t, stale, heldPass{holds: []model.LiveHold{heldHold(1)}}); err == nil {
		t.Fatal("stale suspension succeeded")
	}
	f.listener.listened = false
	f.node("sibling", wf.NodeSucceeded, nil)
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: reasonHoldReleased})
	f.pass(t)
	f.requirePaused(t, `[{"node":"held","uid":"pod-held"}]`)
	f.pass(t)
	f.requireEnded(t, reasonHoldReleased)
}

func TestHoldPauseLeavesRefusedSiblingOutsidePause(t *testing.T) {
	f := newPauseFixture(t, true)
	a, b := heldHold(1), heldHold(1)
	b.Step, b.NodeID, b.PodUID = "sibling", "sibling", "pod-sibling"
	b.Actionable, b.AvailabilityUnknown = false, true
	f.pass(t, a, b)
	f.listener.listened = false
	f.node("held", wf.NodeSucceeded, nil)
	b.AvailabilityUnknown = false
	holdAvailability(&b, inPodNativeReceipts(f.native.w, nil, []model.LiveHold{b}, nil))
	f.pass(t, b)
	b.Reason = model.HoldSecretStepReason
	f.pass(t, b)
	if w := f.native.w; suspended(w) || heldRunEnd(w) != "" || w.Annotations[holdPauseAnnotation] != "" {
		t.Fatal("a refused sibling extended the pause", w.Annotations)
	}
}

func TestPendingHoldAttendanceStaysWithTheObservedPod(t *testing.T) {
	for _, change := range []string{"new Pod", "permanent refusal", "ended"} {
		t.Run(change, func(t *testing.T) {
			f := newPauseFixture(t, true)
			h := heldHold(1)
			h.Actionable, h.Reason = false, "starting"
			f.pass(t, h)
			if f.listener.asks != 1 {
				t.Error("pending Pod did not capture attendance")
			}
			f.listener.listened = false
			switch change {
			case "new Pod":
				h.PodUID, h.Actionable, h.Reason = "replacement", true, ""
				f.pass(t, h)
			case "permanent refusal":
				h.Reason = model.HoldSecretStepReason
				f.pass(t, h)
			case "ended":
				f.node(h.NodeID, wf.NodeFailed, nil)
				f.pass(t)
			}
			if suspended(f.native.w) || pendingHoldPause(f.t) {
				t.Fatal("stale attendance retained the pause", f.native.w.Annotations)
			}
		})
	}
}

func TestHoldPauseChecksForAListenerWhenEligibilitySettles(t *testing.T) {
	f := newPauseFixture(t, false)
	pending := heldHold(1)
	pending.Actionable, pending.Reason = false, "starting"
	f.pass(t, pending)
	if suspended(f.native.w) || pendingHoldPause(f.t) {
		t.Fatal("an unattended pending hold reserved a pause")
	}
	f.listener.listened = true
	f.pass(t, heldHold(1))
	f.requirePaused(t, `[{"node":"held","uid":"pod-held"}]`)
}

func TestHoldPauseKeepsJoiningMemberThroughPodFirstConflict(t *testing.T) {
	for _, podFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "together", true: "pod first"}[podFirst], func(t *testing.T) {
			f := newPauseFixture(t, true)
			a, b := heldHold(1), heldHold(1)
			b.Step, b.NodeID, b.PodUID = "sibling", "sibling", "pod-sibling"
			f.pass(t, a)
			f.listener.listened = false
			stale := f.native.w.DeepCopy()
			f.native.w.ResourceVersion += "1"
			if err := f.e.steerHoldPause(t.Context(), f.t, stale, heldPass{holds: []model.LiveHold{a, b}}); err == nil {
				t.Fatal("expected a stale patch when B joined A's pause")
			}
			f.node(a.NodeID, wf.NodeSucceeded, nil)
			if podFirst {
				f.pass(t)
				f.requirePaused(t, `[{"node":"held","uid":"pod-held"}]`)
			}
			f.node(b.NodeID, wf.NodeFailed, &holdTerminalResult{PodUID: b.PodUID, Generation: 1, Outcome: "expired"})
			f.pass(t)
			f.pass(t)
			f.requireFailure(t, reasonHoldExpired)
		})
	}
}

func TestHoldPauseDropsARefusedOrReplacedProvisionalMember(t *testing.T) {
	for _, change := range []string{"secret step", "deadline", "replacement"} {
		t.Run(change, func(t *testing.T) {
			f := newPauseFixture(t, true)
			h := heldHold(1)
			h.Actionable = false
			h.Reason = "run is still finishing"
			err := f.e.steerHoldPause(t.Context(), f.t, f.native.w.DeepCopy(), heldPass{
				holds: []model.LiveHold{h}, receiptPending: []string{h.NodeID},
			})
			if err != nil {
				t.Fatal(err)
			}
			f.requirePaused(t, `[{"node":"held","uid":"pod-held","awaitingReceipt":true}]`)
			f.listener.listened = false
			switch change {
			case "secret step":
				holdAvailability(&h, inPodSecretRefusal())
			case "deadline":
				holdAvailability(&h, nativeDeadlineRefusal(1))
			case "replacement":
				h.Actionable, h.PodUID, h.Reason = true, "replacement", ""
			}
			f.pass(t, h)
			if w := f.native.w; suspended(w) || w.Annotations[holdPauseAnnotation] != "" || heldRunEnd(w) != "" {
				t.Fatal("a provisional member kept or ended the run", w.Annotations)
			}
		})
	}
}

func TestHoldPausePromotesReservedBatchInEitherOrder(t *testing.T) {
	for _, first := range []int{0, 1} {
		f := newPauseFixture(t, true)
		a, b := heldHold(1), heldHold(1)
		b.Step, b.NodeID, b.PodUID = "sibling", "sibling", "pod-sibling"
		reserved := a
		reserved.Actionable, reserved.Reason = false, "starting"
		f.pass(t, reserved)
		f.listener.listened = false
		batch := []model.LiveHold{a, b}
		f.pass(t, batch[first], batch[1-first])
		f.requirePaused(t, `[{"node":"held","uid":"pod-held"},{"node":"sibling","uid":"pod-sibling"}]`)
		if f.listener.asks != 1 {
			t.Fatalf("batch order %d performed %d listener reads", first, f.listener.asks)
		}
	}
}
