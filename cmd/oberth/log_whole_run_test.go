package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestWholeRunLogEndedOutputUnchanged(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		for _, tail := range []bool{false, true} {
			b := fake.Bindings()
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: status, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}, {Path: "lint", Name: "lint", Status: stepmodel.StepSkipped}}}}}
			b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{Content: "output\n"}}
			app, out, diagnostic := fixture(t, b)
			app.config.Wait = func(context.Context, time.Duration) error { t.Fatal("ended run waited"); return context.Canceled }
			args := []string{"log", "run"}
			if tail {
				args = append(args, "--tail")
			}
			if code := app.run(t.Context(), args); code != 0 || out.String() != "== build ==\noutput\n== lint ==\nrun: run\nresult: "+string(status)+"\n" || diagnostic.Len() != 0 {
				t.Fatal(code, out.String(), diagnostic.String())
			}
		}
	}
}

func TestWholeRunLogTailKeepsUnstartedRefusal(t *testing.T) {
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunQueued, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPending}}}}}
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Error: publicerr.New(publicerr.InvalidTransition, "Step has not started.", "Read the run status and retry the log after the step starts.", nil)}
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error { t.Fatal("tail waited"); return context.Canceled }
	if code := app.run(t.Context(), []string{"log", "run", "--tail"}); code != 1 || !strings.Contains(diagnostic.String(), "Step has not started.") || out.String() != "== build ==\n" {
		t.Fatal(code, out.String(), diagnostic.String())
	}
}

func TestWholeRunLogWaitsForAuthoritativeUnstartedReply(t *testing.T) {
	b := fake.Bindings()
	waits := 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		run := stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepRunning}}}
		if waits > 0 {
			run.Status, run.Steps[0].Status = stepmodel.RunPassed, stepmodel.StepPassed
		}
		return apicontract.RunRecord{RunSummary: run}, nil
	}}
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Run: func(context.Context) (apicontract.LogResult, error) {
		if waits == 0 {
			return apicontract.LogResult{}, publicerr.New(publicerr.InvalidTransition, "Step has not started.", "Read the run status and retry the log after the step starts.", nil)
		}
		return apicontract.LogResult{Content: "output\n"}, nil
	}}
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error {
		if out.Len() != 0 {
			t.Fatal("premature heading", out.String())
		}
		waits++
		return nil
	}
	if code := app.run(t.Context(), []string{"log", "run"}); code != 0 || waits != 1 || out.String() != "== build ==\noutput\nrun: run\nresult: passed\n" {
		t.Fatal(code, waits, out.String(), diagnostic.String())
	}
}

func TestWholeRunLogWaitsInPlanOrder(t *testing.T) {
	for _, initial := range []stepmodel.RunStatus{stepmodel.RunQueued, stepmodel.RunRunning} {
		t.Run(string(initial), func(t *testing.T) {
			b := fake.Bindings()
			waits, reads, logReads := 0, 0, 0
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
				reads++
				return wholeRunLogPlan(initial, waits), nil
			}}
			logs := wholeRunPlanLogs(t, &waits, &logReads)
			b.RunLogs.Handler = logs
			app, out, diagnostic := fixture(t, b)
			app.config.Wait = wholeRunLogPoll(t, &waits, &reads, out)
			if code := app.run(t.Context(), []string{"log", "run", "--pattern", "PASS"}); code != 0 {
				t.Fatal(code, out.String(), diagnostic.String())
			}
			want := "== prepare ==\nPASS prepare\n== test ==\nPASS test\nrun: run\nresult: passed\n"
			if out.String() != want || waits != 4 || logReads != 4 {
				t.Fatal(waits, logReads, out.String())
			}
		})
	}
}

func wholeRunPlanLogs(t *testing.T, waits, logReads *int) *fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult] {
	t.Helper()
	logs := &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{}
	logs.Run = func(context.Context) (apicontract.LogResult, error) {
		(*logReads)++
		inputs, _, _ := logs.Observed()
		q := inputs[len(inputs)-1]
		if *waits == 1 {
			return apicontract.LogResult{}, notStartedLog(stepmodel.RunStep{Status: stepmodel.StepPending}, "")
		}
		if *waits < 3 || q.Pattern == nil || *q.Pattern != "PASS" {
			t.Error("unstarted log probe or pattern lost", *waits, q)
			return apicontract.LogResult{}, context.Canceled
		}
		if q.Step == "prepare" && q.ByteOffset != nil {
			return apicontract.LogResult{Meta: logcontract.Meta{NextByteOffset: 13}}, nil
		}
		return apicontract.LogResult{Content: "PASS " + q.Step + "\n", Meta: logcontract.Meta{NextByteOffset: 13}}, nil
	}
	return logs
}

func TestWholeRunLogNamesStepsThatNeverStart(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		t.Run(string(status), func(t *testing.T) {
			b := fake.Bindings()
			waits := 0
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
				run := stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "lint", Name: "lint", Status: stepmodel.StepSkipped}, {Path: "test", Name: "test", Status: stepmodel.StepPending}}}
				if waits > 0 {
					run.Status = status
				}
				return apicontract.RunRecord{RunSummary: run}, nil
			}}
			logs := &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Error: notStartedLog(stepmodel.RunStep{Status: stepmodel.StepPending}, "")}
			b.RunLogs.Handler = logs
			app, out, diagnostic := fixture(t, b)
			app.config.Wait = func(context.Context, time.Duration) error {
				waits++
				if waits > 1 {
					return context.Canceled
				}
				return nil
			}
			if code := app.run(t.Context(), []string{"log", "run"}); code != 0 || waits != 1 || diagnostic.Len() != 0 {
				t.Fatal(code, waits, out.String(), diagnostic.String())
			}
			if !strings.HasPrefix(out.String(), "lint: step skipped\ntest: step not started\n") {
				t.Fatal("missing one-line step notices", out.String())
			}
			if _, _, calls := logs.Observed(); calls != 2 {
				t.Fatal("unstarted output must be checked initially and at completion", calls)
			}
		})
	}
}

func TestWholeRunLogCancellationWhileWaiting(t *testing.T) {
	b := fake.Bindings()
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Error: notStartedLog(stepmodel.RunStep{Status: stepmodel.StepQueued}, "")}
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunQueued, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepQueued}}}}}
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error { return context.Canceled }
	if code := app.run(t.Context(), []string{"log", "run"}); code != 130 || out.Len() != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
}

func TestWholeRunLogHeldStepWaitsWithoutRepeating(t *testing.T) {
	f, pods, caller := heldLogReader(t)
	bindings := f.svc.Bindings()
	original := bindings.RunLogs.Handler
	logCalls, heldCalls := 0, 0
	bindings.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(ctx context.Context, who apicontract.Caller, request apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		logCalls++
		return original.Prepare(ctx, who, request)
	})
	app, out, diagnostic := fixtureCaller(t, bindings, caller)
	waits := 0
	app.config.Wait = func(ctx context.Context, delay time.Duration) error {
		waits++
		if waits == 1 {
			heldCalls = logCalls
		}
		if logCalls != heldCalls {
			t.Fatal("held wait reread logs", logCalls, heldCalls)
		}
		if waits > 4 {
			return context.Canceled
		}
		if delay != time.Second {
			t.Fatal(delay)
		}
		if !strings.Contains(out.String(), "held; not opened yet, 1 min left; inspect with oberth run get "+f.run.ID) {
			t.Fatal("held step has no way on", out.String())
		}
		if waits == 3 {
			captureReleasedHeldLog(ctx, t, f, pods)
		}
		return nil
	}
	if code := app.run(t.Context(), []string{"log", f.run.ID, "--follow"}); code != 0 || diagnostic.Len() != 0 {
		t.Fatal(code, waits, out.String(), diagnostic.String())
	}
	for _, part := range []string{"== build ==\n", pods.text, "after release\n", "held; not opened yet, 1 min left; inspect with"} {
		if strings.Count(out.String(), part) != 1 {
			t.Fatal("repeated or lost output", part, out.String())
		}
	}
}

func TestWholeRunLogBecomesHeld(t *testing.T) {
	f := newRunningTailFixture(t)
	waits := 0
	f.app.config.Wait = func(ctx context.Context, delay time.Duration) error {
		waits++
		if waits > 4 {
			return context.Canceled
		}
		if delay != time.Second {
			t.Fatal(delay)
		}
		if waits == 1 {
			f.setStatus(ctx, t, stepmodel.StepHeld)
			return nil
		}
		if !strings.Contains(f.out.String(), "held for a fix; inspect with oberth run get "+f.run.ID) {
			t.Fatal("held step has no way on", f.out.String())
		}
		if waits == 3 {
			f.pods.text += "after release\n"
			f.finish(ctx, t)
		}
		return nil
	}
	if code := f.app.run(t.Context(), []string{"log", f.run.ID, "--follow"}); code != 0 || f.diagnostic.Len() != 0 {
		t.Fatal(code, waits, f.out.String(), f.diagnostic.String())
	}
	for _, part := range []string{"== build ==\n", "first live line\n", "after release\n", "held for a fix; inspect with"} {
		if strings.Count(f.out.String(), part) != 1 {
			t.Fatal("repeated or lost output", part, f.out.String())
		}
	}
}

func TestWholeRunLogEndsWithStaleHeldStep(t *testing.T) {
	b := fake.Bindings()
	waits, reads := 0, 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		run := stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepHeld}}}
		if waits > 0 {
			run.Status = stepmodel.RunCancelled
		}
		return apicontract.RunRecord{RunSummary: run}, nil
	}}
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Run: func(context.Context) (apicontract.LogResult, error) {
		reads++
		if reads > 4 {
			return apicontract.LogResult{}, context.Canceled
		}
		return apicontract.LogResult{}, nil
	}}
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error { waits++; return nil }
	if code := app.run(t.Context(), []string{"log", "run", "--follow"}); code != 0 || waits != 1 || reads != 2 || strings.Count(out.String(), "held for a fix") != 1 || !strings.Contains(out.String(), "result: cancelled\n") {
		t.Fatal(code, waits, reads, out.String(), diagnostic.String())
	}
}

func wholeRunLogPlan(initial stepmodel.RunStatus, waits int) apicontract.RunRecord {
	run := stepmodel.RunSummary{ID: "run", Status: initial}
	if waits > 0 {
		run.Steps = []stepmodel.RunStep{{Path: "prepare", Name: "prepare", Status: stepmodel.StepPending}, {Path: "test", Name: "test", Status: stepmodel.StepPending}}
	}
	if waits >= 3 {
		run.Status = stepmodel.RunRunning
		run.Steps[0].Status = stepmodel.StepRunning
		// Parallel output finished before the earlier step was followed.
		run.Steps[1].Status = stepmodel.StepPassed
	}
	if waits >= 4 {
		run.Status = stepmodel.RunPassed
		run.Steps[0].Status = stepmodel.StepPassed
	}
	return apicontract.RunRecord{RunSummary: run}
}

func requireEmptyRunLog(t *testing.T, text string) {
	t.Helper()
	if text != "" {
		t.Fatal("premature output", text)
	}
}

func wholeRunLogPoll(t *testing.T, waits, reads *int, out *bytes.Buffer) func(context.Context, time.Duration) error {
	t.Helper()
	return func(_ context.Context, delay time.Duration) error {
		if delay != time.Second {
			t.Fatal(delay)
		}
		if *waits < 3 {
			requireEmptyRunLog(t, out.String())
		}
		(*waits)++
		if *waits > 4 {
			return context.Canceled
		}
		if *waits <= 3 && *reads != *waits {
			t.Fatal("waiting read the run twice", *waits, *reads)
		}
		return nil
	}
}
