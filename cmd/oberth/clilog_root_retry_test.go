package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRootQueuedRetryKeepsPriorAttemptLogs(t *testing.T) {
	for _, tail := range []bool{false, true} {
		for _, container := range []string{"main", ""} {
			t.Run(fmt.Sprintf("tail=%t/container=%s", tail, container), func(t *testing.T) {
				reader, run, _ := retryLogReader(t, true)
				checkPriorAttemptRead(t, reader, run, apicontract.RunLogsArgs{ID: run.ID, NodeID: "one", Container: container, Tail: new(tail)})
			})
		}
	}
}

func TestRootQueuedRetryCurrentAttemptStillRefuses(t *testing.T) {
	reader, run, _ := retryLogReader(t, true)
	checkQueuedRetryCurrentAttemptRefusal(t, reader, run)
}

func TestRootQueuedRetryCLIShowsHistoryBeforeWaiting(t *testing.T) {
	for _, tail := range []bool{false, true} {
		for _, named := range []bool{false, true} {
			t.Run(fmt.Sprintf("tail=%t/named=%t", tail, named), func(t *testing.T) {
				reader, run, _ := retryLogReader(t, true)
				checkRetryCLIHistoryBeforeWaiting(t, reader, run, retryLogCLIArgs(run.ID, named, tail))
			})
		}
	}
}

func TestRootQueuedRetryCLIFollowsStartedAttempt(t *testing.T) {
	for _, tail := range []bool{false, true} {
		for _, named := range []bool{false, true} {
			t.Run(fmt.Sprintf("tail=%t/named=%t", tail, named), func(t *testing.T) {
				checkRootRetryTransition(t, named, tail)
			})
		}
	}
}

func checkRootRetryTransition(t *testing.T, named, tail bool) {
	t.Helper()
	reader, run, w := retryLogReader(t, true)
	start := rootRetryStarter(t, reader, run, w)
	app, out, diagnostic := fixture(t, failedMainLogService(t, reader).Bindings())
	waits := 0
	app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if strings.Count(out.String(), "first attempt failed\n") != 1 {
			t.Error("prior attempt must print exactly once before waiting", out.String())
		}
		if waits == 1 {
			start(ctx)
			return nil
		}
		if strings.Count(out.String(), "second attempt started\n") != 1 {
			t.Error("started retry output must print before the next wait", out.String())
		}
		return context.Canceled
	}
	code := app.run(t.Context(), retryLogCLIArgs(run.ID, named, tail))
	if code != 130 || waits != 2 || strings.Count(out.String(), "second attempt started\n") != 1 {
		t.Fatal("root log did not follow the started retry", code, waits, out.String(), diagnostic.String())
	}
}

func rootRetryStarter(t *testing.T, reader serverLogs, run stateport.Run, w *wf.Workflow) func(context.Context) {
	t.Helper()
	return func(ctx context.Context) {
		node := w.Status.Nodes["two"]
		node.Phase = wf.NodeRunning
		w.Status.Nodes["two"] = node
		observation, err := argojob.Project(ctx, argojob.Projection{Plan: run.Admission.Plan, Workflow: w})
		if err != nil || len(observation.Steps) != 1 || observation.Steps[0].Status != stepmodel.StepRunning {
			t.Fatal("native retry did not start", observation, err)
		}
		if err = reader.owner.c.store.SaveProgress(ctx, run.ID, stateport.Progress{Steps: observation.Steps}); err != nil {
			t.Fatal(err)
		}
		entry := runlog.ContainerLog{NodeID: "two", Step: observation.Steps[0].Path, PodUID: "new-pod", PodName: "new", Namespace: "ci", Container: "main", Main: true}
		reservation, err := reader.owner.c.logs.Reserve(ctx, run.ID, entry)
		if err != nil {
			t.Fatal(err)
		}
		if err = reservation.Capture(ctx, runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("second attempt started\n"))}); err != nil {
			t.Fatal(err)
		}
	}
}
