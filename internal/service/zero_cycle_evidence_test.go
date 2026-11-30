package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestZeroCycleAssistedNeverEvidence(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	r.Origin.Assisted = true
	f.store.native.SeedRun(r)
	if r.Assistance.Count != 0 {
		t.Fatal("fixture already has an intervention")
	}
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || got.DisplayReason != "assisted; not evidence" || strings.Contains(got.DisplayReason, "×0") {
		t.Fatal("zero-cycle exclusion was hidden or shown as a fix count", got.DisplayReason, err)
	}
	call, err := f.s.PreparePromote(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.PromoteArgs{Repo: repository, SHA: head})
	if err == nil {
		_, err = call(t.Context())
	}
	if err == nil {
		t.Fatal("zero-cycle Assisted run authorized promotion")
	}
}
