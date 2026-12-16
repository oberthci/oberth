package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func unassistedLogFixture(t *testing.T) (serverLogs, stateport.Run, runlog.ContainerLog, *service.Service) {
	t.Helper()
	document := strings.Replace(starterWorkflow(), "entrypoint: build", "entrypoint: pipeline", 1)
	document = strings.Replace(document, "  templates:\n", "  templates:\n    - name: pipeline\n      dag:\n        tasks: [{name: build, template: build}]\n", 1)
	reader, run := realServerLogReaderFor(t, document, strings.Repeat("a", 32))
	if run.Origin.AssistRequested || run.Admission.Plan.Entries[0].HoldArmed {
		t.Fatal("fixture is assisted")
	}
	reader.owner.native = newTestExecutor(t, argojob.Config{Runs: reader.owner.c.store, Workflows: &argofake.Workflows{}})
	entry := runlog.ContainerLog{NodeID: "node", Step: run.Admission.Plan.Entries[0].Path, PodUID: "pod-uid", PodName: "pod", Namespace: "ci", Container: "main", Main: true, State: runlog.Following}
	saveReaderStep(t, reader, run, unassistedLogStep(entry, stepmodel.StepRunning))
	if err := reader.owner.c.logs.Track(t.Context(), run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
	svc := failedMainLogService(t, reader)
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	return reader, run, entry, svc
}

func unassistedLogStep(entry runlog.ContainerLog, status stepmodel.StepStatus) stepmodel.RunStep {
	return stepmodel.RunStep{Path: entry.Step, Name: "build", Status: status, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: entry.NodeID, PodName: entry.PodName, Status: status}}}
}

func TestUnassistedRunningLogTailMCP(t *testing.T) {
	_, run, _, svc := unassistedLogFixture(t)
	raw := heldStatusTool(t, liveLogAPI(t, svc.Bindings()), "run_logs", apicontract.RunLogsArgs{ID: run.ID, Step: "build", Tail: new(true)})
	var result apicontract.LogResult
	if err := json.Unmarshal(raw, &result); err != nil || !result.Meta.Follow || result.Meta.LivePreview || result.Content != "" || len(result.Containers) != 1 {
		t.Fatal("running log lost pending metadata", string(raw), err)
	}
}

func TestUnassistedRunningLogTailCLI(t *testing.T) {
	checkUnassistedRunningLog(t, true)
}

func TestUnassistedRunningLogCLI(t *testing.T) {
	checkUnassistedRunningLog(t, false)
}

func checkUnassistedRunningLog(t *testing.T, tail bool) {
	t.Helper()
	reader, run, entry, svc := unassistedLogFixture(t)
	app, out, diagnostic := fixture(t, svc.Bindings())
	if tail {
		if err := captureUnassistedLog(t.Context(), reader, run.ID, entry); err != nil {
			t.Fatal(err)
		}
	}
	waits := 0
	app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if waits > 3 {
			return context.DeadlineExceeded
		}
		if waits == 1 && !tail {
			return captureUnassistedLog(ctx, reader, run.ID, entry)
		}
		if waits == 3 {
			return reader.owner.c.store.SaveProgress(ctx, run.ID, stateport.Progress{Steps: []stepmodel.RunStep{unassistedLogStep(entry, stepmodel.StepPassed)}})
		}
		return nil
	}
	args := []string{"log", run.ID, "build"}
	if tail {
		args = append(args, "--tail", "--follow")
	}
	code := app.run(t.Context(), args)
	if code != 0 || waits != 3 || strings.Count(out.String(), "unassisted final output\n") != 1 || strings.Count(out.String(), "second captured line\n") != 1 {
		t.Fatal("tail did not follow unassisted step to capture", code, waits, out.String(), diagnostic.String())
	}
}

func captureUnassistedLog(ctx context.Context, reader serverLogs, id string, entry runlog.ContainerLog) error {
	reservation, err := reader.owner.c.logs.Reserve(ctx, id, entry)
	if err != nil {
		return err
	}
	if err := reservation.Capture(ctx, runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("unassisted final output\nsecond captured line\n"))}); err != nil {
		return err
	}
	return nil
}
