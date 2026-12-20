package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPatchedSiblingPassesUseOwnCycleInRunAnswers(t *testing.T) {
	f, _, _ := newSiblingStatusFixture(t)
	first, second := f.run.Admission.Plan.Entries[0], f.run.Admission.Plan.Entries[1]
	savePassingPatchCycle(t, f, passingPatchCycle{first.Path, "node", 1, second.Path})
	savePassingPatchCycle(t, f, passingPatchCycle{second.Path, "other", 2, first.Path})
	savePassingSiblingSteps(t, f)
	if err := f.svc.Finished(t.Context(), service.FinishedRun{RunID: f.run.ID, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	server := storedTailWebServer(t, f, refusalCaller(f))
	mcp := heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID, View: "full"})
	web := storedTailWebRead(t, server, "/api/runs/"+f.run.ID+"?view=full")
	if web.Status != 200 {
		t.Fatal(web.Status, string(web.Body))
	}
	cli, diag, code := runAgreementCLI(t, f, []string{"run", "get", f.run.ID, "--view", "full"})
	if code != 0 {
		t.Fatal(code, cli, diag)
	}
	rawCLI, diag, code := runAgreementCLI(t, f, []string{"run", "get", f.run.ID, "--view", "full", "--json"})
	if code != 0 {
		t.Fatal(code, rawCLI, diag)
	}
	for surface, output := range map[string]string{"MCP": string(mcp), "CLI": cli, "CLI JSON": rawCLI, "web": string(web.Body)} {
		if strings.Contains(strings.ToLower(output), "passed before patch") || !strings.Contains(output, "resumed, passed") {
			t.Errorf("%s misreported the repaired passes: %s", surface, output)
		}
	}
}

type passingPatchCycle struct {
	step, node string
	version    int
	inFlight   string
}

func savePassingPatchCycle(t *testing.T, f *heldStatusFixture, repair passingPatchCycle) {
	t.Helper()
	ctx := t.Context()
	db := f.owner.c.store
	q := stateport.HoldAction{RunID: f.run.ID, Step: repair.step, NodeID: repair.node, PodUID: "pod-" + repair.node, Kind: "cycle",
		Cycle: &stateport.AssistCycleChange{Operation: "reserve", NativeUID: f.run.Origin.NativeUID(), Generation: 1}}
	save := func() {
		r, err := db.Run(ctx, f.run.ID)
		if err != nil {
			t.Fatal(err)
		}
		q.Revision = r.Revision
		if err := db.Assist(ctx, stateport.Action{Actor: "operator"}, q); err != nil {
			t.Fatal(q.Cycle.Operation, err)
		}
	}
	save()
	q.Cycle.Operation = "checkpoint"
	q.Cycle.BeforeDigest = strings.Repeat(string("abc"[repair.version-1]), 64)
	q.Cycle.AfterDigest = strings.Repeat(string("abc"[repair.version]), 64)
	q.Cycle.Patch = &model.AssistPatch{State: "sealed", Digest: q.Cycle.AfterDigest, Size: 1, Files: []string{"sample.txt"}}
	q.Cycle.PrePatchInFlight = []string{repair.inFlight}
	save()
	q.Cycle = &stateport.AssistCycleChange{Operation: "resume", NativeUID: q.Cycle.NativeUID, Generation: 1}
	save()
	q.Cycle.Operation, q.Cycle.Outcome, q.Cycle.Exit = "finish", "passed", new(0)
	save()

}

func savePassingSiblingSteps(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	entries := f.run.Admission.Plan.Entries
	steps := []stepmodel.RunStep{
		{Path: entries[0].Path, Name: entries[0].Name, Status: stepmodel.StepPassed, AttemptCount: 1,
			Attempts: []stepmodel.StepAttempt{{NodeID: "node", PodName: "held-pod", Status: stepmodel.StepPassed}}},
		{Path: entries[1].Path, Name: entries[1].Name, Status: stepmodel.StepPassed, AttemptCount: 1,
			Attempts: []stepmodel.StepAttempt{{NodeID: "other", PodName: "other-pod", Status: stepmodel.StepPassed}}},
	}
	if err := f.owner.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: steps}); err != nil {
		t.Fatal(err)
	}
}
