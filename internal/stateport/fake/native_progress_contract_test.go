package fake_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeProgressStoreContract(t *testing.T) {
	contracttest.Progress(t, func(t *testing.T) contracttest.ProgressFixture {
		f := fake.WithMoving(runFixture(t).Port.(*fake.Runs))
		f.SeedRun(stateport.Run{HasAdmission: true, RunSummary: stepmodel.RunSummary{ID: "progress", Status: stepmodel.RunRunning}, Admission: admissioncontract.PreparedView{Plan: admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "build"}}}}})
		return contracttest.ProgressFixture{Store: f, RunID: "progress", Path: "build",
			Revision: func(ctx context.Context) (int64, error) { r, err := f.Run(ctx, "progress"); return r.Revision, err },
			Steps:    func(ctx context.Context) ([]stepmodel.RunStep, error) { return f.Steps(ctx, "progress") },
		}
	})
}
