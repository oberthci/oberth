package app_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReviewerReproducesExactBranchRun(t *testing.T) {
	t.Parallel()
	f := newForwardFixture(t)
	source := f.branch(t, stepmodel.RunPassed)
	reader := movingCaller()
	reader.Actor.Identity, reader.Actor.Fingerprint = "reader", "reader-key"
	call, err := f.svc.PrepareRunRerun(t.Context(), reader, apicontract.RunRerunArgs{ID: source.ID})
	landedOK(t, err)
	result, err := call(t.Context())
	landedOK(t, err)
	r, err := f.db.Run(t.Context(), result.ID)
	landedOK(t, err)
	if r.Origin.Actor != "reader" || r.Origin.RerunOf != source.ID || r.CommitSHA == nil || *r.CommitSHA != f.git.Commit {
		t.Fatal(r.Origin, r.CommitSHA)
	}
	f.finish(t, r.ID, stepmodel.RunPassed)
	_, err = f.svc.PrepareRunRerun(t.Context(), movingCaller(), apicontract.RunRerunArgs{ID: r.ID})
	if err == nil || publicerr.Classify(err).Code() != publicerr.InvalidTransition {
		t.Fatal("pusher reproduced their own commit", err)
	}
}
