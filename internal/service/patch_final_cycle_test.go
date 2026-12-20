package service_test

import (
	"context"
	"github.com/oberthci/oberth/internal/stateport"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPatchFactsLatestCycleUsesFinalDigest(t *testing.T) {
	for _, mode := range []string{"final", "older", "verified sibling patch", "failed", "later stale cycle", "other run", "other step", "beyond first page"} {
		t.Run(mode, func(t *testing.T) { checkLatestPatchCycle(t, mode) })
	}
}

func checkLatestPatchCycle(t *testing.T, mode string) {
	t.Helper()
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
	r.Assistance = patchCycleHistory(mode, cycle, r.Assistance)
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "contracts", Status: stepmodel.StepPassed}})
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, View: "full"})
	got, err := execute(t.Context(), call, err)
	stale := mode != "final" && mode != "beyond first page" && mode != "verified sibling patch"
	if err != nil || len(got.Steps) != 1 || strings.Contains(got.Steps[0].Detail, "Passed before patch.") != stale || (len(got.PassedBeforePatch) > 0) != stale {
		t.Fatal("incorrect patch qualification", got, err)
	}
	checkLatestPatchCycleList(t, f, stale)
}

func TestResumeReturnsExportNoteWithoutRefusal(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	const note = `Step "build": patch captures secret-bearing source.`
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		q.ExportNote(note)
		return q.BeforeDispatch(ctx)
	}
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
	if err != nil {
		t.Fatal(err)
	}
	got, err := call(t.Context())
	if err != nil || got.Detail != note || got.Cycle != 1 {
		t.Fatal("export uncertainty changed resume", got, err)
	}
}

func patchCycleHistory(mode string, cycle model.AssistCycle, history model.AssistHistory) model.AssistHistory {
	if mode == "verified sibling patch" {
		cycle.BeforeDigest, cycle.AfterDigest = strings.Repeat("b", 64), strings.Repeat("c", 64)
		cycle.Patch.Digest = strings.Repeat("d", 64)
		later := cycle
		later.BeforeDigest, later.AfterDigest = cycle.AfterDigest, strings.Repeat("e", 64)
		history.Patch.Version = 4
		later.Step, later.Sequence, later.Patch = "build", 4, history.Patch
		history.Cycles = []model.AssistCycle{cycle, later}
		history.LastSequence = 4
	}
	if mode == "later stale cycle" {
		later := cycle
		later.Sequence = 4
		later.Patch.Digest = strings.Repeat("b", 64)
		history.LastSequence = 4
		history.Cycles = append(history.Cycles, later)
	}
	if mode == "beyond first page" {
		history.Cycles = nil
		for seq := int64(1); seq <= 205; seq++ {
			c := cycle
			c.Sequence = seq
			c.Step = "other"
			if seq == 205 {
				c.Step = "contracts"
			}
			history.Cycles = append(history.Cycles, c)
		}
		history.LastSequence = 205
	}
	return history
}

func checkLatestPatchCycleList(t *testing.T, f *fixture, stale bool) {
	t.Helper()
	list, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{})
	rows, err := execute(t.Context(), list, err)
	if err != nil || len(rows.Runs) != 1 || len(rows.Runs[0].PassedBeforePatch) != 0 || strings.Contains(rows.Runs[0].Detail, "Steps passed before patch: 1.") != stale {
		t.Fatal("list disagrees", rows, err)
	}
}
