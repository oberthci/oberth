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

func TestWholeRunLogStaleHeldRowAfterRunningKeepsFollowing(t *testing.T) {
	b := fake.Bindings()
	phase := 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		run, step := stepmodel.RunRunning, stepmodel.StepRunning
		if phase == 1 {
			step = stepmodel.StepHeld
		}
		if phase == 2 {
			run, step = stepmodel.RunPassed, stepmodel.StepPassed
		}
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: run, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: step}}}}, nil
	}}
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Run: func(context.Context) (apicontract.LogResult, error) {
		page := apicontract.LogResult{Meta: logcontract.Meta{NextByteOffset: 6}}
		if phase == 0 {
			page.Content = "first\n"
		}
		if phase == 2 {
			page.Content, page.Meta.NextByteOffset = "last\n", 11
		}
		return page, nil
	}}
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error {
		phase++
		if phase > 2 {
			return context.Canceled
		}
		return nil
	}
	code := app.run(t.Context(), []string{"log", "run"})
	if code != 0 || phase != 2 || strings.Count(out.String(), "first\n") != 1 || strings.Count(out.String(), "last\n") != 1 || strings.Contains(out.String(), "held for a fix") {
		t.Fatalf("unverified hold stopped the log: code=%d phase=%d output=%q diagnostic=%q", code, phase, out.String(), diagnostic.String())
	}
}
