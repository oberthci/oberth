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

func TestEarlyLogDrainsCompletionAfterFirstPage(t *testing.T) {
	for _, initial := range []stepmodel.StepStatus{stepmodel.StepQueued, stepmodel.StepRunning} {
		t.Run(string(initial), func(t *testing.T) { checkEarlyLogTerminalDrain(t, initial) })
	}
}

func checkEarlyLogTerminalDrain(t *testing.T, initial stepmodel.StepStatus) {
	b := fake.Bindings()
	reads := 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		status, step := stepmodel.RunRunning, initial
		if reads > 0 {
			status, step = stepmodel.RunPassed, stepmodel.StepPassed
		}
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: status, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: step}}}}, nil
	}}
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			if q.SourceClose {
				return apicontract.LogResult{}, nil
			}
			reads++
			page := apicontract.LogResult{Containers: []apicontract.Container{{NodeID: "node", Container: "main"}}, Meta: logcontract.Meta{Follow: true}}
			if q.SourceOffset != nil {
				page.Meta.SourceUID = "pod"
				if reads == 2 {
					page.Content, page.Meta.SourceOffset = "first\n", 6
				}
				if reads == 3 {
					page.Content, page.Meta.SourceOffset, page.Meta.Follow = "last fragment", 19, false
				}
			}
			return page, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error {
		if reads > 3 {
			return context.DeadlineExceeded
		}
		return nil
	}
	code := app.run(t.Context(), []string{"log", "run", "build"})
	if code != 0 || reads != 3 || strings.Count(out.String(), "first\n") != 1 || strings.Count(out.String(), "last fragment\n") != 1 {
		t.Fatalf("queued entry discarded terminal bytes: code=%d reads=%d output=%q diagnostic=%q", code, reads, out.String(), diagnostic.String())
	}
}
