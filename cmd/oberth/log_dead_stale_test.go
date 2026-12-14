package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestWholeRunLogUnverifiedHoldNeedsConsecutiveStoppedPages(t *testing.T) {
	b := fake.Bindings()
	reads := 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		run, step := stepmodel.RunRunning, stepmodel.StepHeld
		if reads == 9 {
			step = stepmodel.StepRunning
		}
		if reads >= 27 {
			run, step = stepmodel.RunPassed, stepmodel.StepPassed
		}
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: run, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: step}}}}, nil
	}}
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Run: func(context.Context) (apicontract.LogResult, error) {
		reads++
		page := apicontract.LogResult{Meta: logcontract.Meta{Follow: reads == 18}}
		if reads == 27 {
			page.Content = "after stale holds\n"
		}
		return page, nil
	}}
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error {
		if reads > 27 {
			return context.Canceled
		}
		return nil
	}
	code := app.run(t.Context(), []string{"log", "run"})
	if code != 0 || reads != 27 || diagnostic.Len() != 0 {
		t.Fatal(code, reads, out.String(), diagnostic.String())
	}
	if strings.Count(out.String(), "after stale holds\n") != 1 || strings.Contains(out.String(), "held for a fix") {
		t.Fatal("nonconsecutive stale holds ended the log", out.String())
	}
}
