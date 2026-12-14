package main

import (
	"bytes"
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
			checkWholeRunLogQuietWait(t, cancel)
		})
	}
}

func checkWholeRunLogQuietWait(t *testing.T, cancel bool) {
	t.Helper()
	b := fake.Bindings()
	wait := &quietLogWait{cancel: cancel}
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: wait.runRecord}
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
	app.config.Now = func() time.Time { return start.Add(wait.elapsed) }
	app.config.Wait = wait.callback(t, out, cancelRun)
	code := app.run(runContext, []string{"log", "run"})
	_, _, logReads := logs.Observed()
	if cancel {
		if code != 130 || wait.polls != 11 || wait.reads != 11 || logReads != 1 {
			t.Fatal(code, wait.polls, wait.reads, logReads, out.String(), diagnostic.String())
		}
	} else if code != 0 || wait.polls != 14 || wait.reads != 15 || logReads != 2 || !strings.Contains(out.String(), "result: cancelled") {
		t.Fatal(code, wait.polls, wait.reads, logReads, out.String(), diagnostic.String())
	}
}

type quietLogWait struct {
	elapsed      time.Duration
	reads, polls int
	cancel       bool
}

func (w *quietLogWait) runRecord(context.Context) (apicontract.RunRecord, error) {
	w.reads++
	status := stepmodel.RunQueued
	if !w.cancel && w.elapsed >= 22*time.Second {
		status = stepmodel.RunCancelled
	}
	return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: status, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepQueued}}}}, nil
}

func (w *quietLogWait) callback(t *testing.T, out *bytes.Buffer, cancelRun context.CancelFunc) func(context.Context, time.Duration) error {
	t.Helper()
	return func(ctx context.Context, delay time.Duration) error {
		want := time.Second
		if w.elapsed >= 10*time.Second {
			want = 3 * time.Second
		}
		if delay != want {
			t.Fatalf("quiet wait at %s: delay=%s want=%s", w.elapsed, delay, want)
		}
		w.polls++
		if w.reads != w.polls || out.Len() != 0 {
			t.Fatal("quiet wait added reads or premature output", w.reads, w.polls, out.String())
		}
		w.elapsed += delay
		if w.cancel && w.elapsed >= 13*time.Second {
			cancelRun()
			return ctx.Err()
		}
		if w.elapsed > 25*time.Second {
			return context.DeadlineExceeded
		}
		return nil
	}
}
