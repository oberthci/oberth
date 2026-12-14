package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestEarlyLogQueuedRootFollowsNextAttempt(t *testing.T) {
	for _, named := range []bool{false, true} {
		t.Run(map[bool]string{false: "whole", true: "named"}[named], func(t *testing.T) {
			checkEarlyLogQueuedRoot(t, named)
		})
	}
}

func checkEarlyLogQueuedRoot(t *testing.T, named bool) {
	t.Helper()
	b := fake.Bindings()
	gets, phase, waits := 0, 0, 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		gets++
		node, status, step := "one", stepmodel.RunRunning, stepmodel.StepRunning
		if gets == 1 {
			step = stepmodel.StepQueued
		}
		if phase > 0 {
			node = "two"
		}
		if phase == 2 {
			status, step = stepmodel.RunPassed, stepmodel.StepPassed
		}
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: status, Steps: []stepmodel.RunStep{{Path: "", Name: "build", Status: step, Attempts: []stepmodel.StepAttempt{{NodeID: node}}}}}}, nil
	}}
	b.RunLogs.Handler = nativeAttemptLogs(t, &phase)
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error {
		waits++
		phase = 1
		if waits > 1 {
			return context.DeadlineExceeded
		}
		return nil
	}
	args := []string{"log", "run"}
	if named {
		args = append(args, "build")
	}
	code := app.run(t.Context(), args)
	if code != 0 || waits != 1 || strings.Count(out.String(), "one\n") != 1 || strings.Count(out.String(), "two\n") != 500 {
		t.Fatalf("root retry lost live attempt: code=%d waits=%d output=%q diagnostic=%q", code, waits, out.String(), diagnostic.String())
	}
}
