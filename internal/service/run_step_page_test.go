package service_test

import (
	"fmt"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestStepViewPagesFindFailuresBeyondFirstPage(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Steps = nil
	for i := 0; i < 301; i++ {
		status := stepmodel.StepPassed
		if i >= 199 {
			status = stepmodel.StepFailed
		}
		r.Steps = append(r.Steps, stepmodel.RunStep{Path: fmt.Sprintf("step-%03d", i), Name: fmt.Sprintf("step %d", i), Status: status})
	}
	f.store.native.SeedSteps(r.ID, r.Steps)
	for _, view := range []string{"failed", "steps"} {
		for _, offset := range []int{0, 100} {
			call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: r.ID, View: view, StepLimit: 100, StepOffset: offset})
			got, err := execute(t.Context(), call, err)
			if err != nil {
				t.Fatal(err)
			}
			assertFailedStepPage(t, got, offset)
		}
	}
}

func assertFailedStepPage(t *testing.T, got apicontract.RunRecord, offset int) {
	t.Helper()
	want := 100
	if offset == 100 {
		want = 2
	}
	if len(got.Steps) != want || got.Failed != 102 || got.Total != 301 {
		t.Fatal("filtered page lost complete counts", got)
	}
	if offset == 0 && (got.NextStepOffset == nil || *got.NextStepOffset != 100) {
		t.Fatal(got.NextStepOffset)
	}
	if offset == 100 && got.NextStepOffset != nil {
		t.Fatal(got.NextStepOffset)
	}
	for _, step := range got.Steps {
		if step.Status != stepmodel.StepFailed {
			t.Fatal(step)
		}
	}
}
