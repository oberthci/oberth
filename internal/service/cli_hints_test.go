package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCLIHintFullRunKeepsWireAdvice(t *testing.T) {
	f := rejectedNextFixture(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, got.RunSummary, "git push oberth HEAD -o oberth.run=1 # fix and commit first")
}

func TestCLIHintPatchReason(t *testing.T) {
	f := finishedPatchRun(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != stepmodel.RunPassed || got.DisplayReason != "passed before patch; not predictive" || len([]rune(got.DisplayReason)) > 40 {
		t.Fatal(got.DisplayReason)
	}
}
