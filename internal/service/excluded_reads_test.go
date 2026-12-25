package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPassedExcludedAdviceSkipsUnusedRef(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	r.Origin.HoldExcluded = true
	f.store.native.SeedRun(r)
	calls := 0
	f.c.AdviceRef = func(context.Context, string, string) (gitport.Ref, error) {
		calls++
		return gitport.Ref{ObjectSHA: r.ObjectSHA}, nil
	}
	f.restart(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 || got.Next.Name != "run_logs" {
		t.Fatalf("unused ref reads=%d; advice=%s", calls, got.Next.Name)
	}
}
