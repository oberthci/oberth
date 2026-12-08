package argojob_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldCycleChangesDuringResume(t *testing.T) {
	for _, change := range []string{"closed cycle", "terminal run", "finished open cycle"} {
		t.Run(change, func(t *testing.T) {
			f := liveResume(t)
			f.pods.ExecFunc = actionableTransport(f, 1)
			owner := f.config.Runs.(*statefake.Runs)
			runs := &singleBannerRead{assistRuns: owner}
			f.config.Runs = runs
			logs, err := runlog.Open(t.Context(), t.TempDir(), 64<<10)
			compositionOK(t, err)
			defer logs.Close()
			f.config.Logs = logs
			f.config.Pods = assistLogPods{Pods: f.pods, body: "original command output\n"}
			e := argojob.New(f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			f.request.Hold = checkListedHold(t, rows, "")
			f.before = func(ctx context.Context) error { return changeReservedHold(ctx, f, owner, change) }
			actionErr := e.HoldResume(t.Context(), f.request)
			if runs.bannerReads != 0 {
				t.Fatal("changed reservation reached log retention", runs.bannerReads, actionErr)
			}
			rows, err = e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			if len(rows) != 1 || rows[0].Actionable || f.writes != 1 || f.dispatches != 0 {
				t.Fatal("changed reservation reached native dispatch", rows, f.writes, f.dispatches, actionErr)
			}
			want := map[string]string{"closed cycle": "hold release pending", "terminal run": "run cannot resume", "finished open cycle": "hold cycle closed"}[change]
			p := publicerr.Classify(actionErr)
			if actionErr == nil || rows[0].Reason != want || p.Reason() != want || p.Remedy() != rows[0].Remedy {
				t.Fatalf("read reason=%q remedy=%q; action reason=%q remedy=%q; want reason=%q", rows[0].Reason, rows[0].Remedy, p.Reason(), p.Remedy(), want)
			}
		})
	}
}

func changeReservedHold(ctx context.Context, f *liveResumeFixture, owner *statefake.Runs, change string) error {
	r, err := owner.Run(ctx, f.request.Binding.RunID)
	if err != nil {
		return err
	}
	if change == "terminal run" {
		r.Status = stepmodel.RunFailed
		owner.SeedRun(r)
		return nil
	}
	if change == "finished open cycle" {
		r.Assistance.Cycles[0].FinishedAt = new(f.config.Now())
		owner.SeedRun(r)
		return nil
	}
	h := f.request.Hold
	return owner.Assist(ctx, stateport.Action{Actor: "operator"}, stateport.HoldAction{
		RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Revision: r.Revision,
		Cycle: &stateport.AssistCycleChange{Operation: "abandon", NativeUID: r.Origin.NativeUID(), Generation: h.Generation},
	})
}

func TestHoldResumeRequiresReservedCycle(t *testing.T) {
	f := liveResume(t)
	f.pods.ExecFunc = actionableTransport(f, 1)
	reserved := false
	f.request.BeforeResume = func(context.Context) (string, error) {
		reserved = true
		return "missing-cycle", nil
	}
	f.request.BeforeDispatch = func(context.Context) error { t.Fatal("missing reservation accepted"); return nil }
	err := argojob.New(f.config).HoldResume(t.Context(), f.request)
	if !reserved || err == nil || publicerr.Classify(err).Code() != publicerr.NotFound || f.dispatches != 0 {
		t.Fatal("dispatch fence did not require the exact reserved cycle", reserved, f.dispatches, err)
	}
}
