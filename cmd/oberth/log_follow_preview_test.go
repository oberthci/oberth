package main

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFollowHeldLogPrintsCapturedBytesOnce(t *testing.T) {
	t.Parallel()
	reader, run, pods, entry := liveServerLogReader(t)
	if err := reader.owner.c.logs.Append(t.Context(), run.ID, []byte(strings.Repeat("x", 999)+"\n")); err != nil {
		t.Fatal(err)
	}
	pods.text = "line one\nline two\n"
	bindings := fake.Bindings()
	reads := 0
	bindings.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) {
			reads++
			assertRetainedLogRequest(t, q)
			if reads == 2 {
				assertWaitingLogCursor(t, q)
				reservation, err := reader.owner.c.logs.Reserve(ctx, run.ID, entry)
				if err != nil {
					t.Fatal(err)
				}
				if err := reservation.Capture(ctx, runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(pods.text))}); err != nil {
					t.Fatal(err)
				}
			}
			return reader.Read(ctx, run, q)
		}, nil
	})
	bindings.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		summary := stepmodel.RunSummary{ID: run.ID, Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: entry.Step, Name: "build", Status: stepmodel.StepHeld, Attempts: []stepmodel.StepAttempt{{NodeID: entry.NodeID, PodName: entry.PodName}}}}}
		if reads >= 2 {
			summary.Status, summary.Steps[0].Status = stepmodel.RunPassed, stepmodel.StepPassed
		}
		return apicontract.RunRecord{RunSummary: summary}, nil
	}}
	app, out, diagnostic := fixture(t, bindings)
	if code := app.run(t.Context(), []string{"log", run.ID, "build"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	if reads != 3 || pods.Opens != 0 || strings.Count(out.String(), pods.text) != 1 {
		t.Fatal("follow duplicated live bytes or skipped captured output", reads, pods.Opens, out.String())
	}
}

func assertRetainedLogRequest(t *testing.T, q apicontract.RunLogsArgs) {
	t.Helper()
	if !q.Raw {
		t.Error("cursor client requested a live preview")
	}
}

func assertWaitingLogCursor(t *testing.T, q apicontract.RunLogsArgs) {
	t.Helper()
	if q.ByteOffset == nil || *q.ByteOffset != 0 {
		t.Fatal("waiting cursor advanced before capture", q.ByteOffset)
	}
}
