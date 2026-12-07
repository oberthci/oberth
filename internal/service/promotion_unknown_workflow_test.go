package service_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReview2UnknownWorkflowPassCannotSupplyEvidence(t *testing.T) {
	t.Parallel()
	for _, allow := range []bool{false, true} {
		for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunQueued, stepmodel.RunRunning} {
			for _, olderPass := range []bool{false, true} {
				t.Run(fmt.Sprintf("%t/%s/older-pass=%t", allow, status, olderPass), func(t *testing.T) {
					f := setup(t)
					r := f.seed(stepmodel.RunPassed)
					if olderPass {
						r.ID, r.Sequence = strings.Repeat("d", 32), 0
					}
					r.Status, r.Admission.SelectedFile = status, ""
					f.store.native.SeedRun(r)
					promotionPolicy(f, allow)
					assertUnknownWorkflowPromotion(t, f, r.ID, allow)
				})
			}
		}
	}
}

func assertUnknownWorkflowPromotion(t *testing.T, f *fixture, unknownID string, allow bool) {
	t.Helper()
	call, err := f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
	if !allow {
		requireCode(t, err, publicerr.Forbidden)
		if call != nil || len(f.store.native.PublicationValues()) != 0 {
			t.Fatal("unknown workflow authorized publication")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	out, err := call(t.Context())
	if err != nil || out.TestedRunID != "" || out.RunID == "" || out.RunID == unknownID || out.State != string(model.PromotionPending) || len(f.store.native.PublicationValues()) != 0 {
		t.Fatal("unknown workflow reused evidence instead of starting fresh CI", out, err)
	}
	assertFreshWorkflowPromotion(t, f, out)
}

func assertFreshWorkflowPromotion(t *testing.T, f *fixture, out apicontract.PromoteResult) {
	t.Helper()
	r, err := f.store.Run(t.Context(), out.RunID)
	if err != nil || r.Origin.Trigger != model.TriggerPromotion || r.ObjectSHA != head {
		t.Fatal("fresh CI lost the exact promotion commit", r, err)
	}
	p, err := f.store.Promotion(t.Context(), out.ID)
	if err != nil || p.SourceRunID != "" || p.RunID != out.RunID || p.Status != model.PromotionPending {
		t.Fatal("promotion retained unknown workflow evidence", p, err)
	}
}
