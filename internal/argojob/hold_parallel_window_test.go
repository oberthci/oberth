package argojob_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func parallelSiblingState(t *testing.T, f *liveResumeFixture, state string) *core.Pod {
	t.Helper()
	nativeHeldSiblings(t, f)
	p := f.config.Pods.(heldSiblings).second
	w := f.config.Workflows.(*fake.Workflows).Object
	n := w.Status.Nodes["other"]
	switch state {
	case "pending", "pending without Pod":
		p.Status.Phase, n.Phase = core.PodPending, wf.NodePending
	case "terminating", "terminating held":
		p.DeletionTimestamp = new(meta.NewTime(compositionClock()))
	case "terminating finished":
		finishWaitSibling(t, f)
		n = w.Status.Nodes["other"]
		p.DeletionTimestamp = new(meta.NewTime(compositionClock()))
	}
	if state != "terminating held" {
		p.Status.ContainerStatuses = nil
	}
	w.Status.Nodes[n.ID] = n
	if state == "pending without Pod" {
		f.config.Pods = f.pods
	}
	return p
}

func TestParallelSiblingWaitKeepsInspectionAndResumeWindow(t *testing.T) {
	for _, state := range []string{"pending", "pending without Pod", "terminating", "terminating held", "terminating finished"} {
		t.Run(state, func(t *testing.T) {
			f := liveResume(t)
			sibling := parallelSiblingState(t, f, state)
			f.pods.ExecFunc = actionableTransport(f, 1)
			e := argojob.New(f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			h := checkListedHold(t, rows, "resume after 1 active step")
			if h.Actionable || h.Remedy != "Inspect the held step now; retry resume after the other step finishes." {
				t.Fatal("waiting sibling lost inspection guidance or advertised resume", h)
			}
			f.request.Hold = h
			checkHoldActionRefusal(t, e.HoldResume(t.Context(), f.request), h.Remedy)
			if f.writes != 0 || f.dispatches != 0 {
				t.Fatal("sibling wait crossed resume acceptance", f.writes, f.dispatches)
			}
			execActionableHold(t, f, e)
			if state == "pending without Pod" {
				f.config.Pods = heldSiblings{Pods: f.pods, second: sibling}
			}
			f.config.Pods.(heldSiblings).second.DeletionTimestamp = nil
			finishWaitSibling(t, f)
			rows, err = e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			f.request.Hold = checkListedHold(t, rows, "")
			compositionOK(t, e.HoldResume(t.Context(), f.request))
			if f.writes != 1 || f.dispatches != 1 || f.pods.Deletes != 0 {
				t.Fatal("finished sibling closed the in-place resume window", f.writes, f.dispatches)
			}
		})
	}
}

func TestParallelSiblingWaitKeepsSafetyRefusals(t *testing.T) {
	for _, state := range []string{"pending", "terminating"} {
		for _, change := range []string{"changed spec", "missing receipt", "secret step", "result consumed", "expired hold", "terminal run"} {
			t.Run(state+"/"+change, func(t *testing.T) {
				f := liveResume(t)
				parallelSiblingState(t, f, state)
				f.pods.ExecFunc = actionableTransport(f, 1)
				changeQueuedNativeHold(t, f, change)
				changeHoldEligibility(t.Context(), t, f, change)
				err := argojob.New(f.config).HoldResume(t.Context(), f.request)
				if err == nil || publicerr.Classify(err).Reason() == "resume after 1 active step" || f.writes != 0 || f.dispatches != 0 {
					t.Fatal("sibling wait masked a safety refusal", err, f.writes, f.dispatches)
				}
			})
		}
	}
}

func TestDeletingHeldPodStillRefusesInspection(t *testing.T) {
	f := liveResume(t)
	f.pods.Object.DeletionTimestamp = new(meta.NewTime(compositionClock()))
	assertHoldActionsRefuse(t, f, argojob.New(f.config), model.HoldRetryRemedy)
}
