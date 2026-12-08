package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestLiveResumeRejectsStalePodAfterNativeRetry(t *testing.T) {
	for _, suppliedUID := range []string{"pod-uid", ""} {
		t.Run("uid="+suppliedUID, func(t *testing.T) {
			f := heldFixture(t)
			old := fixtureHold(runID)
			q := apicontract.RunResumeArgs{ID: runID, Step: old.Step, PodUID: suppliedUID, HoldGeneration: old.Generation}
			call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), q)
			if err != nil {
				t.Fatal(err)
			}
			// OnError infrastructure retry keeps the step and resets the helper generation.
			replacement := old
			replacement.NodeID, replacement.PodUID, replacement.PodName = "retry-node", "retry-pod-uid", "retry-pod"
			replacement.State = "held"
			f.holds.setLive(runID, []model.LiveHold{replacement})
			before, _ := f.store.Run(t.Context(), runID)
			audits := len(f.store.native.Audits())
			calls := 0
			f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, h model.LiveHold, q service.HoldResumption) error {
				calls++
				if h.NodeID != replacement.NodeID || h.PodUID != replacement.PodUID {
					t.Fatal(h)
				}
				_, err := acceptHeldDispatch(ctx, q)
				return err
			}
			_, err = call(t.Context())
			checkStaleResumeRefusal(t, err, calls)
			after, _ := f.store.Run(t.Context(), runID)
			if after.Revision != before.Revision || after.Assistance.Count != before.Assistance.Count || len(f.store.native.Audits()) != audits+1 {
				t.Fatal("stale resume reached replacement or recorded a cycle", err, calls, after.Assistance)
			}
			assertHoldRefusalAudit(t, f.store.native.Audits()[audits:], "hold pod changed")
			// A freshly listed physical identity can resume generation 1 on the new pod.
			if _, err = resumeLive(t, f, replacement); err != nil || calls != 1 {
				t.Fatal("fresh retry hold cannot resume", err, calls)
			}
		})
	}
}

func checkStaleResumeRefusal(t *testing.T, err error, calls int) {
	t.Helper()
	p := publicerr.Classify(err)
	if err == nil || p.Reason() != "hold pod changed" || p.Remedy() != model.HoldRetryRemedy || calls != 0 {
		t.Fatal("stale resume reached replacement", err, calls)
	}
}

func TestTerminalResumeRefusesLivePodSelector(t *testing.T) {
	f := heldFixture(t)
	r, _ := f.store.Run(t.Context(), runID)
	r.Status = stepmodel.RunFailed
	f.store.native.SeedRun(r)
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, Commit: head, PodUID: fixtureHold(runID).PodUID})
	if err == nil {
		_, err = call(t.Context())
	}
	checkGoneHoldRefusal(t, err, "failed run needs terminal resume", "Resume with the fix commit and no step, pod UID, hold generation or note.")
}
