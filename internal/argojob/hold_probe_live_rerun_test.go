package argojob_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldProbeLiveRerunFailures(t *testing.T) {
	failures := reviewRaceFailures()
	for name, failure := range probeDeadlineFailures() {
		failures[name] = failure
	}
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			checkLiveRerunProbe(t, failure)
		})
	}
}

func checkLiveRerunProbe(t *testing.T, failure error) {
	t.Helper()
	f, e, logs, now := probeActionFixture(t)
	var receipt model.LiveHold
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		receipt = h
		return nil
	}
	recordProbeRaceAction(t, f, e, "resume")
	observe := func() {
		*now = now.Add(16 * time.Second)
		receipt = model.LiveHold{}
		logs.Reset()
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	}
	confirmLive := func() {
		observe()
		if receipt.State != "rerunning" || receipt.Generation != f.request.Hold.Generation || receipt.PodUID != f.request.Hold.PodUID ||
			f.dispatches != 1 || f.pods.Object.Status.ContainerStatuses[0].State.Running == nil {
			t.Fatal("not the same running command")
		}
	}
	confirmLive()
	original := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, _ argojob.ExecRequest) error {
		if ctx.Err() != nil {
			t.Error("not an independent failure")
		}
		return failure
	}
	observe()
	for range 2 {
		observe()
		checkProbeRaceLog(t, logs.String(), "ERROR")
		if !strings.Contains(logs.String(), failure.Error()) {
			t.Fatal("lost the probe cause", logs.String())
		}
	}
	f.pods.ExecFunc = original
	confirmLive()
}

func TestHoldProbeRerunWithLaterEndEvidence(t *testing.T) {
	for _, end := range []string{"release", "cancel", "passed", "terminated"} {
		t.Run(end, func(t *testing.T) {
			f, e, logs, now := probeActionFixture(t)
			recordProbeRaceAction(t, f, e, "resume")
			*now = now.Add(time.Second)
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			switch end {
			case "release", "cancel":
				recordProbeRaceAction(t, f, e, end)
			case "passed":
				setProbeTerminalReceipt(t, f, end)
			}
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
				if end == "terminated" {
					setResumeProbePodState(f.pods, "ended")
				}
				return context.DeadlineExceeded
			}
			*now = now.Add(16 * time.Second)
			logs.Reset()
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			checkProbeRaceLog(t, logs.String(), "DEBUG")
		})
	}
}
