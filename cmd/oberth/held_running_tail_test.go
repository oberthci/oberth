package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHeldWholeRunTailWithRunningSiblingIsFinite(t *testing.T) {
	t.Parallel()
	for _, siblingFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("sibling-first=%t", siblingFirst), func(t *testing.T) {
			f, pods := reviewHeldSiblingTail(t, stepmodel.StepRunning, siblingFirst)
			app, out, diagnostic := fixture(t, f.svc.Bindings())
			waits := 0
			app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.DeadlineExceeded }
			code := app.run(t.Context(), []string{"log", f.run.ID, "--tail"})
			if code != 0 || waits != 0 || pods.execCalls != 0 || pods.opens != 1 || !pods.closed || strings.Count(out.String(), "held failure tail\n") != 1 || strings.Count(out.String(), "== other ==\n") != 1 || strings.Count(out.String(), "step is running\n") != 1 {
				t.Fatal("whole-run held snapshot followed its running sibling", code, waits, pods.execCalls, pods.opens, out.String(), diagnostic.String())
			}
		})
	}
}

func TestHeldWholeRunTailSnapshotsEveryStep(t *testing.T) {
	for _, sibling := range []stepmodel.StepStatus{"", stepmodel.StepRunning, stepmodel.StepPending} {
		for _, siblingFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("sibling=%s/first=%t", sibling, siblingFirst), func(t *testing.T) {
				checkHeldSnapshotCase(t, sibling, siblingFirst)
			})
		}
	}
}

func heldSnapshotRun(sibling stepmodel.StepStatus, siblingFirst bool) stepmodel.RunSummary {
	run := stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepHeld}}}
	if sibling != "" {
		run.Steps = append(run.Steps, stepmodel.RunStep{Path: "other", Name: "other", Status: sibling})
		if siblingFirst {
			run.Steps[0], run.Steps[1] = run.Steps[1], run.Steps[0]
		}
	}
	return run
}

func checkHeldSnapshotCase(t *testing.T, sibling stepmodel.StepStatus, siblingFirst bool) {
	t.Helper()
	run := heldSnapshotRun(sibling, siblingFirst)
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: run}}
	reads := map[string]int{}
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			reads[q.Step]++
			if q.Tail == nil || !*q.Tail || q.Raw {
				t.Error("whole-run held tail requested following", q)
			}
			if sibling == stepmodel.StepPending && q.Step == "other" {
				return apicontract.LogResult{}, publicerr.New(publicerr.InvalidTransition, "Step has not started.", "Read the run status and retry the log after the step starts.", nil)
			}
			return apicontract.LogResult{Content: q.Step + " snapshot\n", Meta: logcontract.Meta{Follow: true, Tail: true}}, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.DeadlineExceeded }
	if code := app.run(t.Context(), []string{"log", "run", "--tail"}); code != 0 || waits != 0 {
		t.Fatal("held snapshot waited or lost output", code, waits, reads, out.String(), diagnostic.String())
	}
	assertSnapshotSteps(t, run, reads, out.String())
}

func assertSnapshotSteps(t *testing.T, run stepmodel.RunSummary, reads map[string]int, text string) {
	t.Helper()
	previous := -1
	for _, step := range run.Steps {
		index := strings.Index(text, "== "+step.Name+" ==")
		if index <= previous {
			t.Fatal("snapshot lost plan order", text)
		}
		previous = index
		switch step.Status {
		case stepmodel.StepHeld, stepmodel.StepRunning:
			if reads[step.Path] != 1 || strings.Count(text, step.Path+" snapshot\n") != 1 {
				t.Fatal("step lost its finite snapshot", reads, text)
			}
		case stepmodel.StepPending:
			if reads[step.Path] != 1 || !strings.Contains(text, "== "+step.Name+" ==\nstep not started\n") {
				t.Fatal("pending sibling was followed", reads, text)
			}
		}
		if step.Status == stepmodel.StepRunning && !strings.Contains(text, "step is running\n") {
			t.Fatal("running sibling lost its status", text)
		}
	}
}

func TestHeldWholeRunTailStaysFiniteAfterHoldResumes(t *testing.T) {
	b := fake.Bindings()
	reads := 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		held := stepmodel.StepHeld
		if reads > 0 {
			held = stepmodel.StepRunning
		}
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: held}, {Path: "other", Name: "other", Status: stepmodel.StepRunning}}}}, nil
	}}
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			reads++
			return apicontract.LogResult{Content: q.Step + " snapshot\n", Meta: logcontract.Meta{Follow: true, Tail: true}}, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.DeadlineExceeded }
	if code := app.run(t.Context(), []string{"log", "run", "--tail"}); code != 0 || waits != 0 || reads != 2 || strings.Count(out.String(), "other snapshot\n") != 1 {
		t.Fatal("resuming a hold turned its snapshot into a follower", code, waits, reads, out.String(), diagnostic.String())
	}
}

type followingTailScope struct {
	name        string
	named, held bool
}

func TestTailScopesKeepFollowing(t *testing.T) {
	for _, scope := range []followingTailScope{
		{"named-held-sibling", true, true},
		{"named-unarmed", true, false},
		{"whole-unarmed", false, false},
	} {
		for _, status := range []stepmodel.StepStatus{stepmodel.StepRunning, stepmodel.StepPending} {
			t.Run(scope.name+"/"+string(status), func(t *testing.T) {
				if status == stepmodel.StepPending {
					checkPendingTailScope(t, scope)
					return
				}
				checkFollowingTailScope(t, scope, status)
			})
		}
	}
}

func checkFollowingTailScope(t *testing.T, scope followingTailScope, status stepmodel.StepStatus) {
	t.Helper()
	b := fake.Bindings()
	waits, reads := 0, 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		return followingTailRecord(status, scope.held, waits), nil
	}}
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			reads++
			if q.Step != "other" || !q.Raw {
				t.Error("named tail left its retained following scope", q)
			}
			if waits == 0 {
				return apicontract.LogResult{Meta: logcontract.Meta{Follow: true}}, nil
			}
			return apicontract.LogResult{Content: "named final output\n"}, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error {
		waits++
		if waits > 1 {
			return context.DeadlineExceeded
		}
		return nil
	}
	args := []string{"log", "run"}
	if scope.named {
		args = append(args, "other")
	}
	code := app.run(t.Context(), append(args, "--tail", "--follow"))
	if code != 0 || waits != 1 || reads != 2 || strings.Count(out.String(), "named final output\n") != 1 || strings.Contains(out.String(), "== build ==") || strings.Contains(out.String(), "step not started") {
		t.Fatal("named tail became a whole-run snapshot", code, waits, reads, out.String(), diagnostic.String())
	}
}

func followingTailRecord(status stepmodel.StepStatus, held bool, waits int) apicontract.RunRecord {
	step := status
	runStatus := stepmodel.RunRunning
	if waits > 0 {
		step = stepmodel.StepPassed
		if !held {
			runStatus = stepmodel.RunPassed
		}
	}
	steps := []stepmodel.RunStep{{Path: "other", Name: "other", Status: step}}
	if held {
		steps = append([]stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepHeld}}, steps...)
	}
	return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: runStatus, Steps: steps}}
}

func checkPendingTailScope(t *testing.T, scope followingTailScope) {
	t.Helper()
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: followingTailRecord(stepmodel.StepPending, scope.held, 0)}
	logs := &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Error: publicerr.New(publicerr.InvalidTransition, "Step has not started.", "Read the run status and retry the log after the step starts.", nil)}
	b.RunLogs.Handler = logs
	t.Cleanup(func() {
		if _, _, reads := logs.Observed(); reads != 1 {
			t.Error("pending selection skipped the authoritative read or added a probe", reads)
		}
	})
	app, _, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error { t.Error("pending tail waited"); return context.Canceled }
	args := []string{"log", "run", "--tail"}
	if scope.named {
		args = append(args, "other")
	}
	if code := app.run(t.Context(), args); code != 1 || !strings.Contains(diagnostic.String(), "Step has not started.") {
		t.Fatal(code, diagnostic.String())
	}
}
