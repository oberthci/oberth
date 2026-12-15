package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHeldRunOverridesQueuedProjection(t *testing.T) {
	for _, queuedStep := range []bool{false, true} {
		f := queuedHeldFixture(t, queuedStep)
		get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
		if err != nil {
			t.Fatal(err)
		}
		assertHeldRecord(t, get)
		if get.Steps[0].Status != stepmodel.StepHeld {
			t.Fatal(get.Steps)
		}
		page, err := f.s.RunList(t.Context(), caller(), viewQuery{})
		if err != nil {
			t.Fatal(err)
		}
		var web apicontract.RunRecord
		readCurrentFailureView(t, f, "/api/runs/"+runID, &web)
		assertHeldRecord(t, web)
		remote := quotaHTTPClient(t, f, workerCaller())
		mcp := quotaCall[apicontract.RunRecord](t, remote, "run_get", apicontract.RunGetArgs{ID: runID})
		assertHeldRecord(t, mcp)
		listed := quotaCall[apicontract.RunPage](t, remote, "run_list", apicontract.RunListArgs{})
		for _, p := range []apicontract.RunPage{page, listed} {
			if len(p.Runs) != 1 {
				t.Fatal(p)
			}
			assertHeldRecord(t, p.Runs[0])
		}
	}
}

func queuedHeldFixture(t *testing.T, queuedStep bool) *fixture {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.native.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status, r.DisplayReason = stepmodel.RunQueued, "starting containers"
	f.store.native.SeedRun(r)
	if queuedStep {
		steps, err := f.store.native.Steps(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		steps[0].Status, steps[0].Attempts[0].Status = stepmodel.StepQueued, stepmodel.StepQueued
		steps[0].DisplayReason = "starting containers"
		f.store.native.SeedSteps(runID, steps)
	}
	return f
}

func assertHeldRecord(t *testing.T, record apicontract.RunRecord) {
	t.Helper()
	if !record.Held || record.Status != stepmodel.RunRunning || record.DisplayReason != stepmodel.ReasonHeld {
		t.Fatal(record)
	}
	wire, err := json.Marshal(record)
	if err != nil || strings.Contains(string(wire), `"status":"queued"`) || strings.Contains(string(wire), "starting containers") {
		t.Fatal(string(wire), err)
	}
}
