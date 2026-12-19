package argojob_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestHoldProbeEndingWithStaleRunningPod(t *testing.T) {
	failures := reviewRaceFailures()
	failures["deadline"] = context.DeadlineExceeded
	failures["remote deadline"] = apierrors.NewInternalError(context.DeadlineExceeded)
	failures["transport"] = errors.New("stream reset by peer")
	for _, end := range []string{"resume", "release", "expired", "wrong generation", "wrong Pod", "malformed", "unknown"} {
		for name, failure := range failures {
			t.Run(end+"/"+name, func(t *testing.T) {
				checkEndingProbe(t, end, name, failure)
			})
		}
	}
}

func checkEndingProbe(t *testing.T, end, name string, failure error) {
	t.Helper()
	f, e, logs, now := probeActionFixture(t)
	want := "DEBUG"
	switch end {
	case "release", "resume":
		recordProbeRaceAction(t, f, e, end)
	default:
		w := f.config.Cache.(*fake.Cache).WorkflowObject
		n := w.Status.Nodes[f.request.Hold.NodeID]
		n.Phase = wf.NodeFailed
		seedTerminalReceipt(t, &n, f.request.Hold, end)
		w.Status.Nodes[n.ID] = n
		if end != "expired" {
			want = "ERROR"
		}
	}
	if name == "transport" {
		want = "ERROR"
	}
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
	// Both Pod reads still say Running. Check again beyond the end grace.
	for i := range 2 {
		*now = now.Add(16 * time.Second)
		logs.Reset()
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
		if i == 0 && want == "ERROR" && (name == "exit137" || name == "missingTask") {
			checkProbeRaceLog(t, logs.String(), "DEBUG")
			continue
		}
		checkProbeRaceLog(t, logs.String(), want)
		if !strings.Contains(logs.String(), failure.Error()) {
			t.Fatal("lost the probe cause", logs.String())
		}
	}
}

func TestHoldProbeDeadlineAtMainExit(t *testing.T) {
	for _, state := range []string{"ended", "running", "replacement", "restart"} {
		t.Run(state, func(t *testing.T) {
			f, e, logs, now := probeActionFixture(t)
			cache := f.config.Cache.(*fake.Cache)
			cache.PodObjects[0] = f.pods.Object.DeepCopy()
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
				setResumeProbePodState(f.pods, state)
				return context.DeadlineExceeded
			}
			*now = now.Add(time.Second)
			logs.Reset()
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			want := "ERROR"
			if state == "ended" {
				want = "DEBUG"
			}
			checkProbeRaceLog(t, logs.String(), want)
		})
	}
}
