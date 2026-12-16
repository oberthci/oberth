package argojob

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/stateport"
	"k8s.io/utils/clock"
)

type startupCheckpointRuns struct {
	periodicCheckpointRuns
	lists int
}

func (r *startupCheckpointRuns) Runs(context.Context, stateport.RunFilter) ([]stateport.Run, error) {
	r.lists++
	return nil, nil
}

func TestCheckpointStartupSweepDoesNotBlockOrRetryRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		timer := clock.RealClock{}
		c := assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "checkpoints"))
		r := assistpatch.Recovery{Manifest: assistpatch.Empty().Manifest("purged", "commit", "native", "pod")}
		if err := c.Save(t.Context(), assistpatch.EmptyChain(), r); err != nil {
			t.Fatal(err)
		}
		calls := 0
		runs := &startupCheckpointRuns{periodicCheckpointRuns: periodicCheckpointRuns{read: func(ctx context.Context, _ string) (stateport.Run, error) {
			calls++
			<-ctx.Done()
			return stateport.Run{}, ctx.Err()
		}}}
		var output bytes.Buffer
		e := newTestExecutor(t, Config{Runs: runs, PatchStore: c, Now: timer.Now, ObservationTimeout: 2 * time.Minute, Logger: slog.New(slog.NewTextHandler(&output, nil))})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- e.Run(ctx) }()
		synctest.Wait()
		if calls != 1 || runs.lists != 2 {
			t.Fatal("startup sweep delayed recovery or failed to start immediately", calls, runs.lists)
		}
		timer.Sleep(2 * time.Minute)
		synctest.Wait()
		if calls != 1 || runs.lists != 2 || !strings.Contains(output.String(), "checkpoint sweep") {
			t.Fatal("sweep failure retried recovery or was not logged", calls, runs.lists, output.String())
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

func TestCheckpointCleanupDoesNotLookupAssistance(t *testing.T) {
	f, dir := retainedCheckpointFixture(t)
	reads := 0
	f.e.config.Runs = periodicCheckpointRuns{checkpointRuns: f.runs, read: func(ctx context.Context, id string) (stateport.Run, error) {
		reads++
		return f.runs.Run(ctx, id)
	}}
	var output bytes.Buffer
	f.e.config.Logger = slog.New(slog.NewTextHandler(&output, nil))
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	tr := &tracking{binding: f.binding}
	f.e.dropPatch(t.Context(), tr)
	if reads != 0 || !tr.patchCleanupDone || strings.Contains(output.String(), "assist checkpoint cleanup") {
		t.Fatal("cleanup waited on assistance metadata or a later attempt", reads, tr.patchCleanupDone, output.String())
	}
}
