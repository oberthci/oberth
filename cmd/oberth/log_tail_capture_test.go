package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFollowingTailReadsAppendedHeldCaptures(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, initial string
		resume        bool
	}{
		{"pending", "", false},
		{"one-page", "marker initial\n", false},
		{"backward-pages", "marker earlier\nmarker initial\n", false},
		{"no-initial-match", "unmatched initial\n", false},
		{"resume-during-backward-pages", "marker earlier\nmarker initial\n", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkFollowingHeldCaptures(t, test.initial, test.resume)
		})
	}
}

func checkFollowingHeldCaptures(t *testing.T, initial string, resume bool) {
	t.Helper()
	reader, run, pods, entry := liveServerLogReader(t)
	// The selected source's absolute end differs from its byte count.
	if err := reader.owner.c.logs.Append(t.Context(), run.ID, []byte("other source\n")); err != nil {
		t.Fatal(err)
	}
	capture := func(sequence int64, source string) {
		t.Helper()
		if err := reader.owner.c.logs.Assist(t.Context(), run.ID, entry, runlog.AssistCapture{Sequence: sequence, Source: io.NopCloser(strings.NewReader(source)), Banner: "##### Oberth assist cycle\n"}); err != nil {
			t.Fatal(err)
		}
	}
	if initial != "" {
		capture(1, initial)
	}
	b := fake.Bindings()
	reads, waits := 0, 0
	checkedAppend := false
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) {
			reads++
			if !q.Raw {
				t.Fatal("following opened a native preview")
			}
			q.Limit = new(1)
			page, err := reader.Read(ctx, run, q)
			if waits == 1 && !checkedAppend {
				checkedAppend = true
				assertAppendedCapturePage(t, page, err)
			}
			return page, err
		}, nil
	})
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		return heldCaptureRecord(run.ID, entry, heldCaptureStatus(reads, resume), waits), nil
	}}
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error {
		waits++
		if waits == 1 {
			capture(2, initial+"marker appended\n")
		}
		if waits > 2 {
			return context.DeadlineExceeded
		}
		return nil
	}
	// Pin retained cursor continuation independently of running-step hold termination.
	session := &flowSession{ctx: t.Context(), app: app}
	defer session.close()
	_, err := session.followStepLog(apicontract.RunLogsArgs{ID: run.ID, Step: entry.Step, Tail: new(true), Pattern: new("marker")}, stepmodel.RunStep{Path: entry.Step, Name: "build", Status: stepmodel.StepHeld}, false, &logSelection{})
	if err != nil || waits != 2 || pods.Opens != 0 {
		t.Fatal("tail lost or replayed a held capture", err, reads, waits, out.String(), diagnostic.String())
	}
	assertCapturedTailOutput(t, initial, out.String())
}

func heldCaptureStatus(reads int, resume bool) bool {
	return reads > 0 && (!resume || reads == 1)
}

func heldCaptureRecord(id string, entry runlog.ContainerLog, held bool, waits int) apicontract.RunRecord {
	status, step := stepmodel.RunRunning, stepmodel.StepRunning
	if held {
		step = stepmodel.StepHeld
	}
	if waits >= 2 {
		status, step = stepmodel.RunPassed, stepmodel.StepPassed
	}
	return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: id, Status: status, Steps: []stepmodel.RunStep{{Path: entry.Step, Name: "build", Status: step, Attempts: []stepmodel.StepAttempt{{NodeID: entry.NodeID}}}}}}
}

func assertAppendedCapturePage(t *testing.T, page apicontract.LogResult, err error) {
	t.Helper()
	if err != nil || !strings.Contains(page.Content, "marker appended\n") {
		t.Error("the next read lost the appended capture", page, err)
	}
}

func assertCapturedTailOutput(t *testing.T, initial, text string) {
	t.Helper()
	if strings.Count(text, "marker appended\n") != 1 {
		t.Fatal("appended capture was lost or replayed", text)
	}
	for _, line := range []string{"marker initial\n", "marker earlier\n"} {
		if strings.Contains(initial, line) && strings.Count(text, line) != 1 {
			t.Fatal("initial tail page was lost or replayed", line, text)
		}
	}
}
