package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestTaskStatusCatalogue(t *testing.T) {
	for _, status := range []string{"working", "completed", "cancelled", "failed"} {
		if err := publicerr.CheckMessage(observationPhrase(status), 40); err != nil {
			t.Fatal(status, err)
		}
	}
}

func TestTaskOversizedResultHasBoundedReceipt(t *testing.T) {
	data, overflow, err := encodeObservationResult(strings.Repeat("x", apicontract.ResponseBytes))
	var result struct {
		IsError bool
		Content []struct{ Type, Text string }
	}
	if err != nil || !overflow || json.Unmarshal(data, &result) != nil || !result.IsError || len(data) > 1024 || len(result.Content) != 1 {
		t.Fatal("oversized observation lost its bounded receipt", len(data), err)
	}
	if !strings.Contains(result.Content[0].Text, "Request a smaller page") {
		t.Fatal("overflow has no narrowing remedy", result)
	}
	var problem struct{ Code publicerr.Code }
	if json.Unmarshal([]byte(result.Content[0].Text), &problem) != nil || !problem.Code.Valid() {
		t.Fatal("overflow receipt is not a CLI-readable refusal", result)
	}
}

func TestTaskOverflowDoesNotConsumeHoldBoundary(t *testing.T) {
	state := observationState{Cursor: 42, Delivered: []string{"already delivered"}}
	before, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	v := stateport.ObservationRecord{State: before}
	state.Cursor, state.Delivered = 44, append(state.Delivered, "undelivered one", "undelivered two")
	if err := freezeObservationResult(&v, &state, strings.Repeat("x", apicontract.ResponseBytes)); err != nil {
		t.Fatal(err)
	}
	if state.Cursor != 42 || len(state.Delivered) != 1 || state.Delivered[0] != "already delivered" || !state.Incomplete {
		t.Fatal("overflow silently consumed undelivered hold notices", state)
	}
}

func TestTaskBaselineIsBoundedAndDetectsChange(t *testing.T) {
	r := stateport.Run{RunSummary: stepmodel.RunSummary{Detail: strings.Repeat("x", apicontract.ResponseBytes)}, Revision: 1}
	baseline, err := observationBaseline(r)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(observationState{Baseline: baseline})
	if err != nil || len(data) > 1024 {
		t.Fatal("observation mirrored a run snapshot", len(data), err)
	}
	r.Revision++
	changed, err := observationBaseline(r)
	if err != nil || baseline == changed {
		t.Fatal("baseline digest missed a run change", err)
	}
}

func TestTaskModelIsolation(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunQueued, stepmodel.RunRunning, stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		data, err := json.Marshal(stepmodel.RunSummary{Status: status, ID: strings.Repeat("f", 32)})
		if err != nil || strings.Contains(string(data), "taskId") || strings.Contains(string(data), "snapshot_needed") {
			t.Fatal(string(data), err)
		}
	}
	for _, s := range []string{"working", "completed", "input_required"} {
		if stepmodel.RunStatus(s).Valid() || model.PromotionStatus(s).Valid() {
			t.Fatal("Task status entered domain", s)
		}
	}
}
