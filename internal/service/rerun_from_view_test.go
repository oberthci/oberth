package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunGetRerunFromFactUsesCurrentHoldAndStepPage(t *testing.T) {
	for _, scene := range []string{"live", "unknown", "closed", "old node", "other run", "no hold"} {
		t.Run(scene, func(t *testing.T) { checkRerunFromView(t, scene) })
	}
}

func checkRerunFromView(t *testing.T, scene string) {

	f := heldFixture(t)
	h := fixtureHold(runID)
	h.State = "held"
	h.RerunFrom = map[string]bool{"producer": true, "off-page": true}
	held := stepmodel.RunStep{Path: h.Step, Name: "held", Status: stepmodel.StepRunning, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: "workflow-uid"}, Attempts: []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}}
	changeViewHold(&h, &held, scene)
	if scene == "closed" {
		h.Actionable = false
	}
	holds := []model.LiveHold{h}
	if scene == "no hold" {
		holds = nil
	}
	f.holds.setLive(runID, holds)
	f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "producer", Name: "producer", Status: stepmodel.StepPassed}, {Path: "sibling", Name: "sibling", Status: stepmodel.StepPassed}, held})
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, StepLimit: 1})
	out, err := execute(t.Context(), call, err)
	if err != nil || len(out.Steps) != 1 || out.Steps[0].RerunFrom != (scene == "live") {
		t.Fatal("wrong live step offer", out, err)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "off-page") || strings.Count(string(raw), "rerun_from") != map[bool]int{true: 1, false: 0}[scene == "live"] {
		t.Fatal("unpaged eligibility payload", string(raw))
	}
	stored, err := f.store.native.Steps(t.Context(), runID)
	if err != nil || stored[0].RerunFrom {
		t.Fatal("advice persisted into native steps", stored, err)
	}
}
