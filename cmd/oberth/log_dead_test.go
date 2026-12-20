package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
)

func TestWholeRunLogUnreadableHoldEnds(t *testing.T) {
	checkUnreadableWholeRunHold(t, false)
}

func TestWholeRunLogUnreadableHoldExplicitFollowWaits(t *testing.T) {
	checkUnreadableWholeRunHold(t, true)
}

func checkUnreadableWholeRunHold(t *testing.T, follow bool) {
	t.Helper()
	f, pods, caller := secondHeldAttempt(t)
	pods.fault = errors.New("test container is gone")
	entry := assistLogEntry(t, serverLogs{f.owner}, f.run.ID)
	err := runlog.Capture(t.Context(), f.owner.c.logs, runlog.SourceCapture{RunID: f.run.ID, Container: entry, Open: func(context.Context) (io.ReadCloser, error) { return nil, pods.fault }})
	if !errors.Is(err, pods.fault) {
		t.Fatal("capture must retain the unavailable-source gap", err)
	}
	b := f.svc.Bindings()
	reads := 0
	b.RunLogs.Handler = countUnreadableHoldPages(t, b.RunLogs.Handler, &reads)
	app, out, diagnostic := fixtureCaller(t, b, caller)
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error {
		waits++
		if waits > 12 {
			return context.Canceled
		}
		return nil
	}
	args := []string{"log", f.run.ID}
	wantCode, wantWaits, wantReads := 0, 9, 10
	wantDiagnostic := ""
	if follow {
		args = append(args, "--follow")
		wantCode, wantWaits, wantReads = 130, 13, 1
		wantDiagnostic = "Stopped.\n"
	}
	code := app.run(t.Context(), args)
	if diagnostic.String() != wantDiagnostic {
		t.Fatal("unexpected diagnostic", diagnostic.String())
	}
	if code != wantCode || waits != wantWaits || reads != wantReads {
		t.Fatalf("unreadable hold: code=%d waits=%d reads=%d; want %d/%d/%d; output=%q diagnostic=%q", code, waits, reads, wantCode, wantWaits, wantReads, out.String(), diagnostic.String())
	}
	if strings.Count(out.String(), "--- FAIL: TestFirst\n") != 1 {
		t.Fatal("retained output missing or repeated", out.String())
	}
	if strings.Count(out.String(), "held; not opened yet, 1 min left; inspect with") != 1 {
		t.Fatal("hold notice missing or repeated", out.String())
	}
}

func countUnreadableHoldPages(t *testing.T, original apicontract.Handler[apicontract.RunLogsArgs, apicontract.LogResult], reads *int) apicontract.Handler[apicontract.RunLogsArgs, apicontract.LogResult] {
	t.Helper()
	return apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(ctx context.Context, c apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		call, err := original.Prepare(ctx, c, q)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) (apicontract.LogResult, error) {
			*reads++
			page, err := call(ctx)
			if page.Meta.Follow || page.Meta.Copying || page.Meta.Reason != "container output incomplete" {
				t.Fatal("fixture did not produce the unavailable container page", page, err)
			}
			return page, err
		}, nil
	})
}
