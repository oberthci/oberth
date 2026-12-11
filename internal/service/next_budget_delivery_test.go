package service_test

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNextForgeBudgetSharedAcrossRepositories(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		other := "origin/team/other"
		f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "origin", Name: "other", Canonical: other})
		seedNextPolicyRows(f, repository, 0)
		seedNextPolicyRows(f, other, 10)
		seedNextMixedRefs(t, f)
		calls := 0
		forge := func(ctx context.Context) error {
			calls++
			// The first lookup uses part of the one budget; the next stalls.
			delay := 2 * time.Second
			if calls > 1 {
				delay = 10 * time.Second
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
				return nil
			}
		}
		f.source.File = func(ctx context.Context, _, _ string) (gitport.Ref, gitport.File, error) {
			err := forge(ctx)
			ref, file, _ := nextPolicyReply("allow")
			return ref, file, err
		}
		f.git.Resolve = func(ctx context.Context, _, ref string) (gitport.Ref, error) {
			return gitport.Ref{Name: ref, ObjectSHA: head, CommitSHA: head}, forge(ctx)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		start := nextBudgetTime()
		page, err := f.s.RunList(ctx, caller(), viewQuery{Limit: 100})
		if err != nil || len(page.Runs) != 6 || ctx.Err() != nil {
			t.Fatal(page, err, ctx.Err())
		}
		if elapsed := nextBudgetTime().Sub(start); elapsed != gitport.CachedHeadWait {
			t.Fatalf("budget repeated across rows/repositories: %s", elapsed)
		}
		if calls != 2 {
			t.Fatalf("started forge I/O after budget expired: calls=%d", calls)
		}
		for i, row := range page.Runs {
			if i > 0 {
				requireNextAdvice(t, row.RunSummary, "oberth log "+row.ID)
			}
		}
		t.Logf("rows=%d repositories=2 forge_calls=%d total=%s", len(page.Runs), calls, nextBudgetTime().Sub(start))
	})
}

func seedNextMixedRefs(t *testing.T, f *fixture) {
	t.Helper()
	// Mix distinct rerun refs with promotion policy reads across repositories.
	rows, err := f.store.native.Runs(t.Context(), stateport.RunFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range rows {
		if i%2 == 0 {
			r.Origin.ResumedFrom = resumedID
			r.Ref = fmt.Sprintf("refs/heads/topic-%d", i)
		}
		f.store.native.SeedRun(r)
	}
}

func TestNextForgeBudgetTaskDelivery(t *testing.T) {
	for _, mode := range []string{"stall", "error", "fast"} {
		t.Run(mode, func(t *testing.T) { checkNextForgeTaskDelivery(t, mode) })
	}
}

func checkNextForgeTaskDelivery(t *testing.T, mode string) {
	t.Helper()
	f, _, _, _ := realNoticeFixture(t)
	// Arm while live, then deliver after the run becomes terminal through the real store.
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "infrastructure", Failure: &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure, Retry: stepmodel.RetryHint{Action: stepmodel.RetryRerun}}}); err != nil {
		t.Fatal(err)
	}
	calls := installNextForge(f, "rerun", mode)
	// This test uses real database I/O, so its deadlines advance wall time.
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	start := nextBudgetTime()
	delivered, err := f.s.ReadTask(ctx, workerCaller(), task.TaskID, false)
	elapsed := nextBudgetTime().Sub(start)
	if err != nil || ctx.Err() != nil {
		t.Fatal("task delivery lost run", err, ctx.Err())
	}
	out := observationPayload[apicontract.WaitResult](t, delivered)
	if out.Run == nil || out.Run.ID != runID || out.Run.Status != stepmodel.RunFailed {
		t.Fatal(out)
	}
	want := "oberth log " + runID
	if mode == "fast" {
		want = "oberth run rerun " + runID
	}
	requireNextAdvice(t, *out.Run, want)
	if elapsed > gitport.CachedHeadWait+time.Second || *calls != 1 {
		t.Fatalf("delivery=%s forge_calls=%d", elapsed, *calls)
	}
	t.Logf("wall elapsed=%s forge_calls=%d next=%q", elapsed, *calls, out.Run.Next)
	checkNextTaskRecovery(t, f, task.TaskID)
}

func checkNextTaskRecovery(t *testing.T, f *fixture, taskID string) {
	t.Helper()
	// A recreated consumer must retry advice instead of retaining the outage.
	f.restart(t)
	recoveredCalls := installNextForge(f, "rerun", "fast")
	recovered := observationPayload[apicontract.WaitResult](t, readObservation(t, f, taskID))
	if recovered.Run == nil || *recoveredCalls != 1 {
		t.Fatal("recreated consumer lost terminal result", recovered, *recoveredCalls)
	}
	requireNextAdvice(t, *recovered.Run, "oberth run rerun "+runID)
}
