package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUnarmedReasonsRenderOnEverySurface(t *testing.T) {
	unarmed := model.UnarmedStep{Step: "tfplan-test", Name: "tfplan-test", Reason: "not armed: retries on failure"}
	run := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Repo: "forge/org/repo", Ref: "topic", Status: stepmodel.RunFailed}, RunCause: model.RunCause{AssistRequested: true}, UnarmedSteps: []model.UnarmedStep{unarmed}}
	for _, value := range []any{run, apicontract.WaitResult{Run: &run.RunSummary, HoldsDrained: true, UnarmedSteps: run.UnarmedSteps}, apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{RunID: run.ID, Step: unarmed.Step}, Reason: unarmed.Reason}}}} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err = json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		handled, err := renderView(&out, decoded, false)
		if !handled && err == nil {
			err = renderObject(&out, "", decoded, false)
		}
		if err != nil || !strings.Contains(out.String(), unarmed.Step) || !strings.Contains(out.String(), unarmed.Reason) {
			t.Fatal(out.String(), err)
		}
		if _, ok := value.(apicontract.RunRecord); ok && strings.Contains(out.String(), "assist available") {
			t.Fatal("unarmed run advertised as available", out.String())
		}
	}
}
