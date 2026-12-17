package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestMCPSourceCursorFollowsRunningBytesThroughCapture(t *testing.T) {
	f := newRunningTailFixture(t)
	f.pods.text = "same\n"
	server := sourceCursorAPI(t, f)
	q := apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(0))}
	var output strings.Builder
	for i, want := range []string{"same\n", "same\n", "", "last\n"} {
		if i == 1 {
			f.pods.text += "same\n"
		}
		if i == 3 {
			f.pods.text += "last\n"
			f.finish(t.Context(), t)
		}
		payload := heldStatusTool(t, server, "run_logs", q)
		var page apicontract.LogResult
		if err := json.Unmarshal(payload, &page); err != nil || page.Content != want || page.Meta.NextByteOffset != 0 || page.Meta.Follow != (i < 3) {
			t.Fatal("MCP left the shared source-cursor path", i, string(payload), err)
		}
		output.WriteString(page.Content)
		q.SourceOffset, q.SourceUID, q.SourceGeneration = new(page.Meta.SourceOffset), page.Meta.SourceUID, new(page.Meta.FollowGeneration)
	}
	if output.String() != "same\nsame\nlast\n" || f.pods.Opens != 1 || !f.pods.closed {
		t.Fatal("source bytes repeated, disappeared, or leaked", output.String(), f.pods.Opens, f.pods.closed)
	}
}

func TestSourceCursorRejectsChangedSource(t *testing.T) {
	f := newRunningTailFixture(t)
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(0))}
	q.SourceUID = "replacement"
	if _, err := f.reader.Read(liveLogContext(t), f.run, q); publicerr.Classify(err).Code() != publicerr.Conflict {
		t.Fatal("source cursor crossed Pod identity", err)
	}
	q.SourceUID, q.SourceGeneration = f.entry.PodUID, new(int64(1))
	if _, err := f.reader.Read(liveLogContext(t), f.run, q); publicerr.Classify(err).Code() != publicerr.Conflict {
		t.Fatal("source cursor crossed a source rotation", err)
	}
}

func TestRetainedFollowerKeepsCursorWhenContainerMetadataEnds(t *testing.T) {
	b := fake.Bindings()
	waits := 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		status, step := stepmodel.RunRunning, stepmodel.StepRunning
		if waits > 0 {
			status, step = stepmodel.RunPassed, stepmodel.StepPassed
		}
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: status, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: step}}}}, nil
	}}
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			page := apicontract.LogResult{Content: "first\n", Meta: logcontract.Meta{NextByteOffset: 6}, Containers: []apicontract.Container{{NodeID: "node", Container: "main"}}}
			if waits > 0 {
				page.Content, page.Containers, page.Meta.NextByteOffset = "last\n", nil, 11
				if q.ByteOffset == nil || *q.ByteOffset != 6 {
					page.Content = "first\nlast\n"
				}
			}
			return page, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error { waits++; return nil }
	if code := app.run(t.Context(), []string{"log", "run", "build"}); code != 0 || out.String() != "== build ==\ncontainer: main\nfirst\nlast\nrun: run\nresult: passed\n" {
		t.Fatal("completion reset a retained cursor", code, out.String(), diagnostic.String())
	}
}

func sourceCursorAPI(t *testing.T, f *runningTailFixture) *api.Server {
	t.Helper()
	b := fake.Bindings()
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) { return f.reader.Read(ctx, f.run, q) }, nil
	})
	return liveLogAPI(t, b)
}

func TestMCPSourcePageFitsEscapedReplyBudget(t *testing.T) {
	for _, body := range []string{strings.Repeat(strings.Repeat("\x01", 1000)+"\n", 3000), strings.Repeat("\n", 500000)} {
		checkMCPSourceBody(t, body)
	}
}

func checkMCPSourceBody(t *testing.T, body string) {
	t.Helper()
	f := newRunningTailFixture(t)
	f.pods.text = body
	server := sourceCursorAPI(t, f)
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(0))}
	var output strings.Builder
	for range 10 {
		payload := heldStatusTool(t, server, "run_logs", q)
		var page apicontract.LogResult
		if err := json.Unmarshal(payload, &page); err != nil {
			t.Fatal(err)
		}
		output.WriteString(page.Content)
		q.SourceOffset, q.SourceUID = new(page.Meta.SourceOffset), page.Meta.SourceUID
		if !page.Meta.HasMore {
			break
		}
	}
	if output.String() != f.pods.text {
		t.Fatal("bounded MCP pages lost source bytes", output.Len(), len(f.pods.text))
	}
}

func TestMCPSourceCursorStopsAtHold(t *testing.T) {
	f, _, _ := heldLogReader(t)
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(0))}
	payload := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_logs", q)
	var page apicontract.LogResult
	if err := json.Unmarshal(payload, &page); err != nil || page.Meta.Follow || page.Meta.Reason != "held; not picked up yet, 1 min left" {
		t.Fatal("MCP kept following a verified live hold", string(payload), err)
	}
}

func TestSourceReadReservesUntilSourceCloses(t *testing.T) {
	f := newRunningTailFixture(t)
	active := 0
	ctx := apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) {
		active++
		return func() {
			if !f.pods.closed {
				t.Error("source reservation released before closing")
			}
			active--
		}, nil
	})
	f.pods.OnLogs = func() {
		if active != 1 {
			t.Error("source opened without its reservation", active)
		}
	}
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(0))}
	page, err := f.reader.Read(ctx, f.run, q)
	if err != nil || active != 1 {
		t.Fatal("source cursor lost its reservation", err, active)
	}
	q.SourceUID, q.SourceClose = page.Meta.SourceUID, true
	if _, err = f.reader.Read(ctx, f.run, q); err != nil || active != 0 {
		t.Fatal("closing cursor retained reservation", err, active)
	}
}

func TestWholeRunningTailReturnsAtHoldBeforePendingSibling(t *testing.T) {
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning, Next: nextFixture("oberth log run build"), Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepHeld}, {Path: "other", Name: "other", Status: stepmodel.StepPending}}}}}
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			if q.Step == "other" {
				return apicontract.LogResult{}, notStartedLog(stepmodel.RunStep{Status: stepmodel.StepPending}, "")
			}
			return apicontract.LogResult{Content: "held failure\n", Meta: logcontract.Meta{LivePreview: true, Reason: stepmodel.ReasonHeld}}, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.Canceled }
	if code := app.run(t.Context(), []string{"log", "run", "--tail"}); code != 0 || waits != 0 || strings.Count(out.String(), "held failure\n") != 1 || !strings.Contains(out.String(), "== other ==\nstep not started") {
		t.Fatal("whole-run snapshot waited on a pending sibling", code, waits, out.String(), diagnostic.String())
	}
	requireServerNext(t, out.String(), "oberth log run build")
}

func TestHeldSourceFlushesFinalFragmentBeforeStopping(t *testing.T) {
	f, pods, _ := heldLogReader(t)
	pods.text = "last fragment"
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(0))}
	payload := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_logs", q)
	var page apicontract.LogResult
	if err := json.Unmarshal(payload, &page); err != nil || page.Content != pods.text || page.Meta.Follow {
		t.Fatal("hold discarded the final fragment", string(payload), err)
	}
}

func TestTerminalSourceFlushesBeforeArchiveCapture(t *testing.T) {
	f := newRunningTailFixture(t)
	f.run.Status = stepmodel.RunPassed
	f.pods.text = "last fragment"
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(0))}
	page, err := f.reader.Read(liveLogContext(t), f.run, q)
	if err != nil || page.Content != f.pods.text || page.Meta.Follow {
		t.Fatal("terminal source waited for archive capture", page, err)
	}
}

func TestSourceFollowerDrainsAfterTerminalObservation(t *testing.T) {
	b := fake.Bindings()
	reads := 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		status, step := stepmodel.RunRunning, stepmodel.StepRunning
		if reads > 1 {
			status, step = stepmodel.RunPassed, stepmodel.StepPassed
		}
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: status, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: step}}}}, nil
	}}
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			if q.SourceClose {
				return apicontract.LogResult{}, nil
			}
			reads++
			page := apicontract.LogResult{Containers: []apicontract.Container{{NodeID: "node", Container: "main"}}, Meta: logcontract.Meta{Follow: true}}
			if reads == 2 {
				page.Content, page.Meta.SourceUID, page.Meta.SourceOffset = "first\n", "pod", 6
			}
			if reads == 3 {
				page.Content, page.Meta.SourceUID, page.Meta.SourceOffset, page.Meta.Follow = "last fragment", "pod", 19, false
			}
			return page, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error {
		if reads > 3 {
			return context.DeadlineExceeded
		}
		return nil
	}
	if code := app.run(t.Context(), []string{"log", "run", "build", "--tail", "--follow"}); code != 0 || reads != 3 || strings.Count(out.String(), "last fragment\n") != 1 {
		t.Fatal("run_get completion discarded a source page", code, reads, out.String(), diagnostic.String())
	}
}

func TestFinishedTailWithOrphanSourceKeepsSnapshot(t *testing.T) {
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunCancelled, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepRunning}}}}}
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		if q.SourceOffset != nil {
			t.Error("finished tail entered a new native follow")
		}
		return func(context.Context) (apicontract.LogResult, error) {
			return apicontract.LogResult{Content: "retained\n", Meta: logcontract.Meta{Follow: true, NextByteOffset: 9}, Containers: []apicontract.Container{{NodeID: "node", Container: "main"}}}, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
	if code := app.run(t.Context(), []string{"log", "run", "build", "--tail"}); code != 0 || strings.Count(out.String(), "retained\n") != 1 {
		t.Fatal("finished tail changed", code, out.String(), diagnostic.String())
	}
}

func TestSourceFollowerChangesNativeAttemptFromBeginning(t *testing.T) {
	b := fake.Bindings()
	phase, waits := 0, 0
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		node, status, step := "one", stepmodel.RunRunning, stepmodel.StepRunning
		if phase > 0 {
			node = "two"
		}
		if phase == 2 {
			status, step = stepmodel.RunPassed, stepmodel.StepPassed
		}
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: status, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: step, Attempts: []stepmodel.StepAttempt{{NodeID: node}}}}}}, nil
	}}
	b.RunLogs.Handler = nativeAttemptLogs(t, &phase)
	app, out, diagnostic := fixture(t, b)
	app.config.Wait = func(context.Context, time.Duration) error {
		waits++
		phase = 1
		if waits > 1 {
			return context.DeadlineExceeded
		}
		return nil
	}
	if code := app.run(t.Context(), []string{"log", "run", "build", "--tail", "--follow"}); code != 0 || strings.Count(out.String(), "one\n") != 1 || strings.Count(out.String(), "two\n") != 500 {
		t.Fatal("follow lost a native attempt", code, waits, out.Len(), diagnostic.String())
	}
	if strings.Count(out.String(), "Log source changed; output starts again.\n") != 1 {
		t.Fatal("replacement Pod was not announced", out.String())
	}
}

func nativeAttemptLogs(t *testing.T, phase *int) apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult] {
	t.Helper()
	return func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			page := apicontract.LogResult{Containers: []apicontract.Container{{NodeID: "one", Container: "main"}}, Meta: logcontract.Meta{Follow: true}}
			if q.SourceOffset != nil {
				page.Meta.SourceUID, page.Meta.SourceOffset = "pod-one", 4
				if *phase == 0 {
					page.Content = "one\n"
				} else {
					page.Meta.Follow = false
				}
			}
			if q.NodeID == "two" {
				if tailSnapshot(q) {
					t.Error("future attempt started from a historical tail")
				}
				*phase = 2
				page = apicontract.LogResult{Content: strings.Repeat("two\n", 500), Containers: []apicontract.Container{{NodeID: "two", Container: "main"}}, Meta: logcontract.Meta{NextByteOffset: 2000}}
			}
			return page, nil
		}, nil
	}
}
