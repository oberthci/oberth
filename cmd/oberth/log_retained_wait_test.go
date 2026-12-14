package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestWholeRunLogReadsRetainedBeforeWaiting(t *testing.T) {
	for _, root := range []bool{false, true} {
		for _, mode := range []string{"unknown", "restored"} {
			reader, run := retainedCLIState(t, root, mode)
			app, out, diagnostic := fixture(t, failedMainLogService(t, reader).Bindings())
			waits := 0
			app.config.Wait = func(ctx context.Context, _ time.Duration) error {
				waits++
				if !strings.Contains(out.String(), "main output\n") {
					t.Error("waiting hid retained output")
				}
				if waits > 1 {
					return context.Canceled
				}
				current, err := reader.owner.c.store.Run(ctx, run.ID)
				if err != nil {
					t.Fatal(err)
				}
				return reader.owner.c.store.Finish(ctx, stateport.Action{}, stateport.RunUpdate{ID: run.ID, Revision: current.Revision, Status: stepmodel.RunCancelled})
			}
			if code := app.run(t.Context(), []string{"log", run.ID}); code != 0 || waits != 1 || strings.Count(out.String(), "main output\n") != 1 {
				t.Fatal(root, mode, code, waits, out.String(), diagnostic.String())
			}
		}
	}
}

func TestWholeRunLogProbesUnstartedOutputOnce(t *testing.T) {
	reader, run := retainedCLIState(t, false, "empty")
	b := failedMainLogService(t, reader).Bindings()
	logs, get := b.RunLogs.Handler, b.RunGet.Handler
	logReads, runReads, waits := 0, 0, 0
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(ctx context.Context, who apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		logReads++
		return logs.Prepare(ctx, who, q)
	})
	b.RunGet.Handler = apicontract.HandlerFunc[apicontract.RunGetArgs, apicontract.RunRecord](func(ctx context.Context, who apicontract.Caller, q apicontract.RunGetArgs) (apicontract.Call[apicontract.RunRecord], error) {
		runReads++
		return get.Prepare(ctx, who, q)
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error {
		waits++
		if logReads != 1 || runReads != waits || out.Len() != 0 {
			t.Error("waiting repeated a probe or printed early", logReads, runReads, waits, out.String())
		}
		if waits == 3 {
			return context.Canceled
		}
		return nil
	}
	if code := app.run(t.Context(), []string{"log", run.ID}); code != 130 || waits != 3 {
		t.Fatal(code, waits, diagnostic.String())
	}
}

func TestWholeRunLogReadsRetainedAtCompletion(t *testing.T) {
	reader, run := retainedCLIState(t, false, "empty")
	app, out, diagnostic := fixture(t, failedMainLogService(t, reader).Bindings())
	waits := 0
	app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if waits > 1 {
			return context.Canceled
		}
		captureReaderContainersContext(ctx, t, reader, run)
		current, err := reader.owner.c.store.Run(ctx, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		return reader.owner.c.store.Finish(ctx, stateport.Action{}, stateport.RunUpdate{ID: run.ID, Revision: current.Revision, Status: stepmodel.RunCancelled})
	}
	if code := app.run(t.Context(), []string{"log", run.ID}); code != 0 || waits != 1 || strings.Count(out.String(), "main output\n") != 1 {
		t.Fatal(code, waits, out.String(), diagnostic.String())
	}
}
