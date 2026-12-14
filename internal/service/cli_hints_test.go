package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCLIHintFullRunUsesNewBranch(t *testing.T) {
	f := rejectedNextFixture(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, got.RunSummary, "git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1 # fix; commit first")
}

func TestCLIHintPatchReason(t *testing.T) {
	f := finishedPatchRun(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != stepmodel.RunPassed || got.DisplayReason != "patch was not checked by every step" || len([]rune(got.DisplayReason)) > 40 {
		t.Fatal(got.DisplayReason)
	}
}
