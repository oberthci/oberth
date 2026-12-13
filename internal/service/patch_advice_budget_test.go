package service_test

import (
	"context"
	"fmt"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
	"testing/synctest"
	"time"
)

func TestSavedPatchAdvicePreservesReadBudget(t *testing.T) {
	for _, reader := range []string{"run_get", "run_wait"} {
		for _, limit := range []time.Duration{time.Second, 8 * time.Second} {
			t.Run(reader+"/"+limit.String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { checkSavedPatchReadBudget(t, reader, limit) })
			})
		}
	}
}

func checkSavedPatchReadBudget(t *testing.T, reader string, limit time.Duration) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	r.Origin.AssistRequested, r.Origin.Assisted = true, true
	r.FinishedAt = new(f.c.Now())
	r.Assistance = model.AssistHistory{Count: 1, Patch: model.AssistPatch{State: "sealed", Digest: head, Size: 9, Version: 1}}
	f.store.native.SeedRun(r)
	f.holds.PatchFunc = func(ctx context.Context, _ stateport.Run, _ apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		<-ctx.Done()
		return apicontract.RunPatch{}, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	start := nextBudgetTime()
	rows, err := nextBudgetRead(ctx, f, reader)
	elapsed := nextBudgetTime().Sub(start)
	if err != nil || elapsed != min(gitport.CachedHeadWait, limit/2) || ctx.Err() != nil || len(rows) != 1 {
		t.Fatalf("patch advice consumed %s: elapsed=%s err=%v request=%v", reader, elapsed, err, ctx.Err())
	}
	requireNextAdvice(t, rows[0], stateport.AssistPatchUnavailable)
}

func TestSavedPatchList1240NoPatchReads(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	r.Origin.AssistRequested, r.Origin.Assisted = true, true
	r.Assistance = model.AssistHistory{Count: 1, Patch: model.AssistPatch{State: "sealed", Digest: head, Size: 9, Version: 1}}
	f.store.native.SeedRun(r)
	for i := range 1239 {
		r.ID = fmt.Sprintf("%032x", i+1)
		f.store.native.SeedRun(r)
	}
	calls := 0
	f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		calls++
		return apicontract.RunPatch{}, nil
	}
	start := nextBudgetTime()
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: repository, Limit: 200})
	if err != nil || len(page.Runs) != 200 || calls != 0 {
		t.Fatal(len(page.Runs), calls, err)
	}
	t.Logf("1240 stored runs, page=%d, patch reads=%d, elapsed=%s", len(page.Runs), calls, nextBudgetTime().Sub(start))
}
