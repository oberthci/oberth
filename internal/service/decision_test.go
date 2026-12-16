package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestElicitationDecisionTarget(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	r.Origin.ResumedFrom = strings.Repeat("b", 32)
	r.Origin.Assisted = true
	f.store.native.SeedRun(r)
	call, err := f.s.PrepareRunNext(t.Context(), workerCaller(), apicontract.RunNextArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	got, err := call(t.Context())
	if err != nil || got.RunID != r.ID || got.FixSHA != *r.CommitSHA || got.Decision != "" || eventTestText(got.NextCommand) != "" {
		t.Fatal(got, err)
	}
	r.Status = stepmodel.RunFailed
	f.store.native.SeedRun(r)
	if _, err := call(t.Context()); err == nil {
		t.Fatal("changed resumed result was accepted")
	}
}
