package argojob

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestReviewShutdownCaptureKeepsIndependentFailure(t *testing.T) {
	for _, failure := range []error{syscall.ENOSPC, errors.New("database writer is locked"), errors.New("API disconnected"), context.DeadlineExceeded} {
		t.Run(failure.Error(), func(t *testing.T) {
			e, tr, _, _ := reviewR2Executor(t, &reviewR2Reporter{})
			defer e.collector.queue.ShutDown()
			var output bytes.Buffer
			e.config.Logger = slog.New(slog.NewTextHandler(&output, nil))
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			logs := &shutdownLogStore{fail: func(context.Context) error {
				stop()
				return failure
			}}
			e.config.Logs = logs
			e.captureBatch(ctx, captureJob{binding: tr.binding, entries: []runlog.ContainerLog{{Step: "build", PodUID: "pod", Container: "main"}}})
			if logs.calls != 1 || strings.Count(output.String(), "level=ERROR") != 1 || !strings.Contains(output.String(), failure.Error()) {
				t.Fatalf("independent failure hidden: calls=%d, log=%q, cause=%v", logs.calls, output.String(), failure)
			}
		})
	}
}

type reviewShutdownRecoveryRuns struct {
	collectionRunReader
	stop  context.CancelFunc
	calls int
}

func (r *reviewShutdownRecoveryRuns) Runs(ctx context.Context, _ stateport.RunFilter) ([]stateport.Run, error) {
	r.calls++
	if r.calls == 1 {
		return nil, errors.New("database unavailable before shutdown")
	}
	r.stop()
	return nil, ctx.Err()
}

func TestReviewShutdownRecoveryKeepsEarlierFailure(t *testing.T) {
	e, tr, _, _ := reviewR2Executor(t, &reviewR2Reporter{})
	defer e.collector.queue.ShutDown()
	e.Untrack(tr.binding.Workflow.Name)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	runs := &reviewShutdownRecoveryRuns{stop: stop}
	e.config.Runs = runs
	var output bytes.Buffer
	e.config.Logger = slog.New(slog.NewTextHandler(&output, nil))
	if err := e.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if runs.calls != 2 || strings.Count(output.String(), "level=ERROR") != 1 || !strings.Contains(output.String(), "database unavailable before shutdown") {
		t.Fatalf("earlier recovery failure hidden: calls=%d, log=%q", runs.calls, output.String())
	}
}
