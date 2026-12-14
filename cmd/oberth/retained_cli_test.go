package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestRetainedCLIWithoutStepObservations(t *testing.T) {
	for _, root := range []bool{false, true} {
		for _, mode := range []string{"unknown", "finished", "restored", "empty"} {
			t.Run(fmt.Sprintf("root=%t/%s", root, mode), func(t *testing.T) {
				reader, run := retainedCLIState(t, root, mode)
				for _, named := range []bool{false, true} {
					for _, tail := range []bool{false, true} {
						t.Run(fmt.Sprintf("named=%t/tail=%t", named, tail), func(t *testing.T) {
							checkRetainedCLIState(t, reader, mode, retryLogCLIArgs(run.ID, named, tail))
						})
					}
				}
			})
		}
	}
}

func retainedCLIState(t *testing.T, root bool, mode string) (serverLogs, stateport.Run) {
	t.Helper()
	document := starterWorkflow()
	if !root {
		document = strings.Replace(document, "entrypoint: build", "entrypoint: pipeline", 1)
		document = strings.Replace(document, "  templates:\n", "  templates:\n    - name: pipeline\n      dag:\n        tasks: [{name: build, template: build}]\n", 1)
	}
	reader, run := realServerLogReaderFor(t, document, strings.Repeat("d", 32))
	if mode != "empty" {
		captureReaderContainers(t, reader, run)
	}
	if mode == "finished" {
		archiveTestOK(t, reader.owner.c.store.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: run.ID, Revision: run.Revision, Status: stepmodel.RunFailed}))
	}
	if mode == "restored" {
		restoreRetainedCLIState(t, reader)
	}
	run, err := reader.owner.c.store.Run(t.Context(), run.ID)
	archiveTestOK(t, err)
	if len(run.Steps) != 0 {
		t.Fatal("fixture unexpectedly observed execution", run.Steps)
	}
	return reader, run
}

func restoreRetainedCLIState(t *testing.T, reader serverLogs) {
	t.Helper()
	opts := stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema, WithHistory: true}
	var snapshot bytes.Buffer
	_, err := reader.owner.c.store.Snapshot(t.Context(), opts, &snapshot)
	archiveTestOK(t, err)
	backup, err := store.NewBackup(filepath.Join(t.TempDir(), "source.db"))
	archiveTestOK(t, err)
	dest := filepath.Join(t.TempDir(), "restored.db")
	_, err = backup.Restore(t.Context(), stateport.RestoreRequest{Options: opts, Destination: dest}, bytes.NewReader(snapshot.Bytes()))
	archiveTestOK(t, err)
	db, err := store.Open(t.Context(), dest, store.DefaultOptions(reader.owner.c.clock.Now))
	archiveTestOK(t, err)
	t.Cleanup(func() { _ = db.Close() })
	reader.owner.c.store = db
}

func checkRetainedCLIState(t *testing.T, reader serverLogs, mode string, args []string) {
	t.Helper()
	b := failedMainLogService(t, reader).Bindings()
	original, reads := b.RunLogs.Handler, 0
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(ctx context.Context, caller apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		reads++
		return original.Prepare(ctx, caller, q)
	})
	app, out, diagnostic := fixture(t, b)
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.Canceled }
	code := app.run(t.Context(), args)
	if reads != 1 {
		t.Fatal("CLI added a probe or skipped the authoritative read", reads, code, out.String(), diagnostic.String())
	}
	if mode == "empty" {
		if len(args) == 2 {
			checkEmptyRetainedCLIWait(t, code, waits, out.String())
			return
		}
		if code != 1 || waits != 0 || !strings.Contains(diagnostic.String(), "Step has not started.") || strings.Contains(out.String(), "main output") {
			t.Fatal("true empty selection did not refuse", code, waits, out.String(), diagnostic.String())
		}
		return
	}
	if strings.Count(out.String(), "main output\n") != 1 || strings.Contains(diagnostic.String(), "Step has not started.") {
		t.Fatal("CLI hid retained evidence", code, waits, out.String(), diagnostic.String())
	}
	checkRetainedCLIFollow(t, mode, code, waits)
}

func checkEmptyRetainedCLIWait(t *testing.T, code, waits int, output string) {
	t.Helper()
	if code != 130 || waits != 1 || output != "" {
		t.Fatal("whole-run empty selection did not wait", code, waits, output)
	}
}

func checkRetainedCLIFollow(t *testing.T, mode string, code, waits int) {
	t.Helper()
	wantCode, wantWaits := 130, 1 // The fake waiter cancels ordinary following.
	if mode == "finished" {
		wantCode, wantWaits = 0, 0
	}
	if code != wantCode || waits != wantWaits {
		t.Fatal("retained read changed ordinary following", mode, code, waits)
	}
}

func TestHeldSnapshotReadsRetainedQueuedSibling(t *testing.T) {
	f := queuedSnapshotFixture(t, false, false)
	entry := runlog.ContainerLog{NodeID: "retained-other", Step: "other", PodUID: "retained-pod", PodName: "retained-pod", Namespace: "runs", Container: "main", Main: true}
	reservation, err := f.owner.c.logs.Reserve(t.Context(), f.run.ID, entry)
	archiveTestOK(t, err)
	archiveTestOK(t, reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("retained queued sibling\n"))}))
	app, out, diagnostic := fixture(t, f.svc.Bindings())
	app.config.Wait = func(context.Context, time.Duration) error {
		t.Error("held snapshot waited")
		return context.Canceled
	}
	if code := app.run(t.Context(), []string{"log", f.run.ID, "--tail"}); code != 0 || strings.Count(out.String(), "retained queued sibling\n") != 1 || strings.Contains(out.String(), "step not started") {
		t.Fatal("snapshot skipped retained evidence", code, out.String(), diagnostic.String())
	}
}
