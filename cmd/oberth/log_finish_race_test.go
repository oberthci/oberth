package main

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRetainedFollowerDrainsAfterTerminalObservation(t *testing.T) {
	for _, test := range []terminalLogRace{
		{name: "first page", finishAfterRead: 1},
		{name: "empty poll", finishAfterRead: 2},
		{name: "reconnect during status", finishAfterRead: 2, reconnect: true},
		{name: "terminal follow hint", finishAfterRead: 2, reconnect: true, finalFollowHint: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			bindings := fake.Bindings()
			waits := 0
			bindings.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
				return test.status(t)
			}}
			bindings.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, request apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
				return func(context.Context) (apicontract.LogResult, error) {
					return test.page(t, request), nil
				}, nil
			})
			app, out, diagnostic := fixture(t, bindings)
			app.config.Wait = func(context.Context, time.Duration) error {
				waits++
				if waits > test.finishAfterRead {
					t.Fatal("unexpected wait", test.finished, waits)
				}
				return nil
			}
			if code := app.run(t.Context(), []string{"log", "12345678", "build"}); code != 0 {
				t.Fatal(code, diagnostic.String())
			}
			rotationResult{out: out.String(), diagnostic: diagnostic.String()}.check(t, false)
			if test.reads != test.finishAfterRead+1 || waits != test.finishAfterRead || test.reconnected != test.reconnect {
				t.Fatal("wrong drain ordering", test.reads, waits, test.reconnected)
			}
		})
	}
}

// terminalLogRace publishes the final append only in the status callback,
// forcing the preceding log page to be stale without any wall-clock window.
type terminalLogRace struct {
	name                       string
	finishAfterRead            int
	reconnect, finalFollowHint bool
	reads                      int
	finished, reconnected      bool
}

func (r *terminalLogRace) status(t *testing.T) (apicontract.RunRecord, error) {
	t.Helper()
	if r.reads == r.finishAfterRead {
		if r.reconnect && !r.reconnected {
			r.reconnected = true
			return apicontract.RunRecord{}, publicerr.New(publicerr.Forbidden, "Caller credentials are invalid.", "Reconnect with a current bearer or verified client certificate.", nil)
		}
		r.finished = true
	}
	run := stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepRunning}}}
	if r.finished {
		run.Status, run.Steps[0].Status = stepmodel.RunPassed, stepmodel.StepPassed
	}
	t.Logf("run_get after log read %d: %s", r.reads, run.Status)
	return apicontract.RunRecord{RunSummary: run}, nil
}

func (r *terminalLogRace) page(t *testing.T, request apicontract.RunLogsArgs) apicontract.LogResult {
	t.Helper()
	r.reads++
	if r.reads > r.finishAfterRead+1 {
		t.Fatal("terminal drain did not stop", r.reads)
	}
	if r.reads == 1 && request.ByteOffset != nil || r.reads > 1 && (request.ByteOffset == nil || *request.ByteOffset != 16) {
		t.Fatal("retained cursor changed", r.reads, request.ByteOffset)
	}
	page := apicontract.LogResult{Meta: logcontract.Meta{NextByteOffset: 16, Follow: true}}
	if r.reads == 1 {
		page.Content = "before-rotation\n"
	}
	if r.finished {
		page.Content, page.Meta.NextByteOffset, page.Meta.Follow = "after-rotation\n", 31, r.finalFollowHint
	}
	t.Logf("run_logs read %d: content=%q follow=%v", r.reads, page.Content, page.Meta.Follow)
	return page
}
