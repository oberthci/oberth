package main

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldParticipationCLIAndClaim(t *testing.T) {
	for _, reason := range []string{"held; no agent waiting; ends 12:20 UTC", "held; agent waiting; ends 12:20 UTC", "told lane@box 1 min ago", "lane@box is on it, last action 1 min ago", "lane@box session ended 12:01", ""} {
		t.Run(reason, func(t *testing.T) {
			checkHoldParticipationCLI(t, reason)
		})
	}
}

func TestHoldClaimCLI(t *testing.T) {
	end := time.Date(2026, 1, 1, 12, 20, 0, 0, time.UTC)
	b := fake.Bindings()
	h := &fake.Handler[apicontract.RunHoldClaimArgs, apicontract.RunHoldClaimResult]{Value: apicontract.RunHoldClaimResult{End: end}}
	b.RunHoldClaim.Handler = h
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"run", "hold", "claim", "12345678", "build", "--hold-generation", "1", "--expect-s", "120", "--note", "checking inputs"}); code != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	inputs, _, calls := h.Observed()
	if calls != 1 || inputs[0].ExpectS == nil || *inputs[0].ExpectS != 120 || inputs[0].Note != "checking inputs" || !strings.Contains(out.String(), "12:20") {
		t.Fatal(inputs, calls, out.String())
	}
}

func checkHoldParticipationCLI(t *testing.T, reason string) {
	t.Helper()
	for _, surface := range []string{"get", "list"} {
		b := fake.Bindings()
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepHeld, DisplayReason: "held for a fix", HoldReason: reason}}}}}
		b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{Step: "build"}, HoldReason: reason}}}}
		app, out, diagnostic := fixture(t, b)
		args := []string{"run", "get", "12345678"}
		if surface == "list" {
			args = []string{"run", "hold", "list", "12345678"}
		}
		if code := app.run(t.Context(), args); code != 0 || reason != "" && !strings.Contains(out.String(), reason) {
			t.Fatal(code, out.String(), diagnostic.String())
		}
		if reason == "" && strings.Contains(out.String(), "lane@box") {
			t.Fatal("ended hold retained worker", out.String())
		}
	}
}
