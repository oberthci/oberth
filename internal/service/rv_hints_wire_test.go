package service_test

import "testing"

func TestRVHintsReleasedNextValue(t *testing.T) {
	f := rejectedNextFixture(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, got.RunSummary, "git push oberth HEAD -o oberth.run=1 # fix and commit first")
}
