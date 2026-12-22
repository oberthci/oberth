package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReleaseRerunRetainsAdmissionFailureAction(t *testing.T) {
	for _, state := range []string{"failed", "accepted", "started"} {
		t.Run(state, func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunFailed)
			r.Release, r.Origin.Trigger, r.Ref = true, model.TriggerTag, "refs/tags/v1.0.0"
			f.store.native.SeedRun(r)
			warning := "Ask an administrator to rerun with oberth run rerun next."
			if state == "accepted" {
				warning = "After this run settles, push a new commit with -o oberth.run=1."
			}
			if state == "started" {
				warning = ""
			}
			f.starter.Start = func(context.Context, service.StartRequest) (apicontract.Receipt, error) {
				return apicontract.Receipt{ID: "next", State: state, Warning: warning}, nil
			}
			call, err := f.s.PrepareRunRerun(t.Context(), adminCaller(), apicontract.RunRerunArgs{ID: r.ID})
			out, err := execute(t.Context(), call, err)
			if err != nil || out.ID != "next" || out.State != state || !strings.Contains(out.Warning, warning) || !strings.Contains(out.Warning, "release steps may run again") {
				t.Fatal("release caller discarded admission action", out, err)
			}
		})
	}
}
