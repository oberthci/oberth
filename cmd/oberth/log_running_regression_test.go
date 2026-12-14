package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunningTailDeliversLiveLinesExactlyOnce(t *testing.T) {
	f := newRunningTailFixture(t)
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		switch waits {
		case 1:
			f.assertLine(t, "first live line\n")
			f.pods.text += "second live line\n"
		case 2:
			f.assertLine(t, "second live line\n")
			f.finish(ctx, t)
		default:
			return context.DeadlineExceeded
		}
		return nil
	}
	f.follow(t, &waits, 2)
	f.assertLine(t, "first live line\n")
	f.assertLine(t, "second live line\n")
}

func TestRunningTailReturnsWhenStepHolds(t *testing.T) {
	f := newRunningTailFixture(t)
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if waits > 1 {
			return context.DeadlineExceeded
		}
		f.pods.Object.Status.ContainerStatuses[0].Ready = true
		f.setStatus(ctx, t, stepmodel.StepHeld)
		return nil
	}
	f.follow(t, &waits, 1)
	if strings.Count(f.out.String(), "held for a fix\n") != 1 {
		t.Fatal("hold did not print its stop reason", f.out.String())
	}
}

func TestRunningTailNeverReprintsAtCompletion(t *testing.T) {
	f := newRunningTailFixture(t)
	f.captureCheckpoint(t.Context(), t, 1)
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		switch waits {
		case 1:
			f.assertLine(t, "first live line\n")
			f.pods.text += "second live line\n"
			f.captureCheckpoint(ctx, t, 2)
		case 2:
			f.assertLine(t, "second live line\n")
			f.finish(ctx, t)
		default:
			return context.DeadlineExceeded
		}
		return nil
	}
	f.follow(t, &waits, 2)
	f.assertLine(t, "first live line\n")
	f.assertLine(t, "second live line\n")
}

type runningTailFixture struct {
	beforeRead      func(context.Context, *apicontract.RunLogsArgs)
	reader          serverLogs
	run             stateport.Run
	pods            *liveLogPods
	entry           runlog.ContainerLog
	status          stepmodel.StepStatus
	app             application
	out, diagnostic *bytes.Buffer
}

func newRunningTailFixture(t *testing.T) *runningTailFixture {
	t.Helper()
	f := newRunningTailStateFixture(t)
	f.bindApplication(t)
	return f
}

func newRunningTailStateFixture(t *testing.T) *runningTailFixture {
	t.Helper()
	reader, run, pods, entry := liveServerLogReader(t)
	pods.Object.Status.ContainerStatuses[0].Ready = false
	pods.text = "first live line\n"
	return &runningTailFixture{reader: reader, run: run, pods: pods, entry: entry, status: stepmodel.StepRunning}
}

func (f *runningTailFixture) bindApplication(t *testing.T) {
	t.Helper()
	b := fake.Bindings()
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) {
			if q.SourceOffset != nil {
				q.SourceStopped = f.status == stepmodel.StepHeld || f.run.Status == stepmodel.RunPassed
			}
			if f.beforeRead != nil {
				f.beforeRead(ctx, &q)
			}
			return f.reader.Read(ctx, f.run, q)
		}, nil
	})
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: f.run.ID, Status: f.run.Status, Steps: []stepmodel.RunStep{f.step()}}}, nil
	}}
	f.app, f.out, f.diagnostic = fixture(t, b)
}

func (f *runningTailFixture) step() stepmodel.RunStep {
	return stepmodel.RunStep{Path: f.entry.Step, Name: "build", Status: f.status, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: f.entry.NodeID, PodName: f.entry.PodName, Status: f.status}}}
}

func (f *runningTailFixture) setStatus(ctx context.Context, t *testing.T, status stepmodel.StepStatus) {
	t.Helper()
	f.status = status
	if err := f.reader.owner.c.store.SaveProgress(ctx, f.run.ID, stateport.Progress{Steps: []stepmodel.RunStep{f.step()}}); err != nil {
		t.Fatal(err)
	}
}

func (f *runningTailFixture) captureCheckpoint(ctx context.Context, t *testing.T, sequence int64) {
	t.Helper()
	if err := f.reader.owner.c.logs.Assist(ctx, f.run.ID, f.entry, runlog.AssistCapture{Sequence: sequence, Source: io.NopCloser(strings.NewReader(f.pods.text)), Banner: "##### Oberth assist cycle\n"}); err != nil {
		t.Fatal(err)
	}
}

func (f *runningTailFixture) finish(ctx context.Context, t *testing.T) {
	t.Helper()
	reservation, err := f.reader.owner.c.logs.Reserve(ctx, f.run.ID, f.entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := reservation.Capture(ctx, runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(f.pods.text))}); err != nil {
		t.Fatal(err)
	}
	f.run.Status = stepmodel.RunPassed
	f.setStatus(ctx, t, stepmodel.StepPassed)
}

func (f *runningTailFixture) follow(t *testing.T, waits *int, want int) {
	t.Helper()
	code := f.app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail", "--follow"})
	if code != 0 || *waits != want {
		t.Fatalf("follower did not return: code=%d waits=%d want=%d output=%q diagnostic=%q", code, *waits, want, f.out.String(), f.diagnostic.String())
	}
}

func (f *runningTailFixture) assertLine(t *testing.T, line string) {
	t.Helper()
	if count := strings.Count(f.out.String(), line); count != 1 {
		t.Errorf("line must print exactly once, got %d: line=%q output=%q", count, line, f.out.String())
	}
}

func TestRunningTailDrainsCaptureAddedDuringBackwardPages(t *testing.T) {
	f := newRunningTailFixture(t)
	f.pods.text += "second live line\n"
	f.captureCheckpoint(t.Context(), t, 1)
	rawReads := 0
	f.beforeRead = func(ctx context.Context, q *apicontract.RunLogsArgs) {
		q.Limit = new(1)
		if q.SourceOffset != nil {
			return
		}
		rawReads++
		if rawReads == 2 {
			f.pods.text += "third live line\n"
			f.captureCheckpoint(ctx, t, 2)
		}
	}
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		switch waits {
		case 1:
			f.assertLine(t, "third live line\n")
			f.pods.text += "fourth live line\n"
		case 2:
			f.assertLine(t, "fourth live line\n")
			f.finish(ctx, t)
		default:
			return context.DeadlineExceeded
		}
		return nil
	}
	f.follow(t, &waits, 2)
	previous := -1
	for _, line := range []string{"first live line\n", "second live line\n", "third live line\n", "fourth live line\n"} {
		f.assertLine(t, line)
		position := strings.Index(f.out.String(), line)
		if position <= previous {
			t.Fatal("retained tail and live handoff reordered output", f.out.String())
		}
		previous = position
	}
}
