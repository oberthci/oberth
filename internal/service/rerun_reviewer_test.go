package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReviewerRerunsPassedBranchEvidence(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	who := workerCaller()
	who.Actor.Identity, who.Actor.Fingerprint = "reader", "reader-key"
	f.store.Actors[who.Actor.Fingerprint] = who.Actor
	f.starter.Start = func(_ context.Context, q service.StartRequest) (apicontract.Receipt, error) {
		if q.RerunOf != r.ID || q.Request.Actor.Identity != "reader" || q.Request.ObjectSHA != head || q.Request.Ref != r.Ref {
			t.Fatal(q)
		}
		return apicontract.Receipt{ID: "reproduced"}, nil
	}
	call, err := f.s.PrepareRunRerun(t.Context(), who, apicontract.RunRerunArgs{ID: r.ID})
	out, err := execute(t.Context(), call, err)
	if err != nil || out.ID != "reproduced" {
		t.Fatal(out, err)
	}
}

func TestReproductionCannotAuthorizeOriginalPusher(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	r.Origin.RerunOf = r.ID
	r.ID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	r.Origin.Actor = "reader"
	f.store.native.SeedRun(r)
	_, err := f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
	requireCode(t, err, publicerr.InvalidTransition)
}
