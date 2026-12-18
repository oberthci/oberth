package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCLIHoldPatchOnlyLogNext(t *testing.T) {
	for _, form := range [][]string{{"build"}, {"build", "--tail"}, {"build", "--pattern", "failure"}, nil} {
		t.Run(strings.Join(form, " "), func(t *testing.T) {
			b := fake.Bindings()
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{
				RunSummary: stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepHeld}}},
				Holds:      []model.LiveHold{{HeldNotice: model.HeldNotice{RunID: "deadbeef", Step: "build", PatchOnly: true, Actionable: true}, State: "held"}},
			}}
			b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{Content: "failure\n", Meta: logcontract.Meta{Reason: stepmodel.ReasonHeld}}}
			app, out, diag := fixture(t, b)
			if code := app.run(t.Context(), append([]string{"log", "deadbeef"}, form...)); code != 0 {
				t.Fatal(code, diag.String())
			}
			if strings.Contains(out.String(), "next: oberth run hold exec ") {
				t.Fatal("patch-only hold advertises disabled exec", out.String())
			}
			fields, err := readPrinted(t, cliHoldNext(t, out.String(), "run patch"))
			if err != nil || fields["id"] != "deadbeef" || fields["step"] != "build" {
				t.Fatal(fields, err, out.String())
			}
		})
	}
}
