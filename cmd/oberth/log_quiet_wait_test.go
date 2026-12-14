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

func TestWholeRunLogQuietWaitBacksOffAfterTenSeconds(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "finish", true: "cancel during longer wait"}[cancel], func(t *testing.T) {
			b := fake.Bindings()
			elapsed := time.Duration(0)
			reads := 0
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
				reads++
				status := stepmodel.RunQueued
				if !cancel && elapsed >= 22*time.Second {
					status = stepmodel.RunCancelled
				}
				return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: status, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepQueued}}}}, nil
			}}
			logs := &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Error: notStartedLog(stepmodel.RunStep{Status: stepmodel.StepQueued}, "")}
			b.RunLogs.Handler = logs
			b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Run: func(context.Context) (apicontract.WaitResult, error) {
				t.Fatal("poll fallback must not depend on a run_wait reply")
				return apicontract.WaitResult{}, context.Canceled
			}}
			app, out, diagnostic := fixture(t, b)
			runContext, cancelRun := context.WithCancel(t.Context())
			defer cancelRun()
			start := app.config.Time()
			app.config.Now = func() time.Time { return start.Add(elapsed) }
			polls := 0
			app.config.Wait = func(ctx context.Context, delay time.Duration) error {
				want := time.Second
				if elapsed >= 10*time.Second {
					want = 3 * time.Second
				}
				if delay != want {
					t.Fatalf("quiet wait at %s: delay=%s want=%s", elapsed, delay, want)
				}
				polls++
				if reads != polls || out.Len() != 0 {
					t.Fatal("quiet wait added reads or premature output", reads, polls, out.String())
				}
				elapsed += delay
				if cancel && elapsed >= 13*time.Second {
					cancelRun()
					return ctx.Err()
				}
				if elapsed > 25*time.Second {
					return context.DeadlineExceeded
				}
				return nil
			}
			code := app.run(runContext, []string{"log", "run"})
			_, _, logReads := logs.Observed()
			if cancel {
				if code != 130 || polls != 11 || reads != 11 || logReads != 1 {
					t.Fatal(code, polls, reads, logReads, out.String(), diagnostic.String())
				}
			} else if code != 0 || polls != 14 || reads != 15 || logReads != 2 || !strings.Contains(out.String(), "result: cancelled") {
				t.Fatal(code, polls, reads, logReads, out.String(), diagnostic.String())
			}
		})
	}
}
