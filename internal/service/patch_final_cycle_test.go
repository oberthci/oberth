package service_test

import (
	"context"
	"github.com/oberthci/oberth/internal/stateport"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPatchFactsLatestCycleUsesFinalDigest(t *testing.T) {
	for _, mode := range []string{"final", "older", "failed", "later stale cycle", "other run", "other step", "beyond first page"} {
		t.Run(mode, func(t *testing.T) {
			f := heldFixture(t)
			f.holds.PatchFunc = func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
				return apicontract.RunPatch{}, nil
			}
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			final := model.AssistPatch{State: "sealed", Digest: strings.Repeat("a", 64), Version: 3}
			cycle := model.AssistCycle{RunID: runID, NativeUID: r.Origin.NativeUID(), Step: "contracts", Sequence: 3, Outcome: "passed", Patch: final}
			switch mode {
			case "older":
				cycle.Patch.Digest = strings.Repeat("b", 64)
			case "failed":
				cycle.Outcome = "failed"
			case "other run":
				cycle.RunID = "other"
			case "other step":
				cycle.Step = "build"
			}
			r.Status, r.Origin.Assisted = stepmodel.RunPassed, true
			r.Origin.PassedBeforePatch, r.Origin.PrePatchInFlight = []string{"contracts"}, []string{"contracts"}
			r.Assistance = model.AssistHistory{Count: 1, LastSequence: 3, Patch: final, Cycles: []model.AssistCycle{cycle}}
			if mode == "later stale cycle" {
				later := cycle
				later.Sequence = 4
				later.Patch.Digest = strings.Repeat("b", 64)
				r.Assistance.LastSequence = 4
				r.Assistance.Cycles = append(r.Assistance.Cycles, later)
			}
			if mode == "beyond first page" {
				r.Assistance.Cycles = nil
				for seq := int64(1); seq <= 205; seq++ {
					c := cycle
					c.Sequence = seq
					c.Step = "other"
					if seq == 205 {
						c.Step = "contracts"
					}
					r.Assistance.Cycles = append(r.Assistance.Cycles, c)
				}
				r.Assistance.LastSequence = 205
			}
			f.store.native.SeedRun(r)
			f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "contracts", Status: stepmodel.StepPassed}})
			call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
			got, err := execute(t.Context(), call, err)
			stale := mode != "final" && mode != "beyond first page"
			if err != nil || len(got.Steps) != 1 || strings.Contains(got.Steps[0].Detail, "Passed before patch.") != stale || (len(got.PassedBeforePatch) > 0) != stale {
				t.Fatal("incorrect patch qualification", got, err)
			}
			list, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{})
			rows, err := execute(t.Context(), list, err)
			if err != nil || len(rows.Runs) != 1 || (len(rows.Runs[0].PassedBeforePatch) > 0) != stale {
				t.Fatal("list disagrees", rows, err)
			}
		})
	}
}
