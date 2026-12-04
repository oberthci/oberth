package argojob

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

type periodicCheckpointRuns struct {
	checkpointRuns
	read func(context.Context, string) (stateport.Run, error)
}

func (r periodicCheckpointRuns) Runs(context.Context, stateport.RunFilter) ([]stateport.Run, error) {
	return nil, nil
}

func (r periodicCheckpointRuns) Run(ctx context.Context, id string) (stateport.Run, error) {
	return r.read(ctx, id)
}

func periodicCheckpointRead(t *testing.T, calls *int, ctx context.Context) (stateport.Run, error) {
	t.Helper()
	*calls++
	deadline, ok := ctx.Deadline()
	timer := clock.RealClock{}
	if !ok || deadline.Sub(timer.Now()) > time.Minute {
		t.Error("periodic sweep has no total deadline")
	}
	if *calls == 2 {
		return stateport.Run{}, publicerr.New(publicerr.NotFound, "Run is absent", "Inspect the Workflow.", nil)
	}
	<-ctx.Done()
	return stateport.Run{}, ctx.Err()
}

func TestCheckpointPeriodicSweepRetriesTimesOutAndJoinsShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		timer := clock.RealClock{}
		c := assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "checkpoints"))
		calls := 0
		runs := periodicCheckpointRuns{read: func(ctx context.Context, id string) (stateport.Run, error) {
			return periodicCheckpointRead(t, &calls, ctx)
		}}
		e := New(Config{Runs: runs, PatchStore: c, Now: timer.Now, ObservationTimeout: 2 * time.Minute})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- e.Run(ctx) }()
		synctest.Wait() // Startup completed with no checkpoint to discover.
		r := assistpatch.Recovery{Manifest: assistpatch.Empty().Manifest("purged", "commit", "native", "pod")}
		if err := c.Save(t.Context(), assistpatch.EmptyChain(), r); err != nil {
			t.Fatal(err)
		}
		timer.Sleep(11 * time.Minute)
		synctest.Wait()
		if calls != 1 {
			t.Fatal("healthy observer never scheduled a periodic sweep", calls)
		}
		if _, err := c.Load(t.Context(), "purged", r.Manifest.Chain); err != nil {
			t.Fatal("timed-out lookup discarded unconfirmed bytes", err)
		}
		timer.Sleep(9 * time.Minute)
		synctest.Wait()
		if calls != 2 {
			t.Fatal("periodic sweep did not retry", calls)
		}
		if _, err := c.Load(t.Context(), "purged", r.Manifest.Chain); err == nil {
			t.Fatal("periodic sweep retained a purged run")
		}
		if err := c.Save(t.Context(), assistpatch.EmptyChain(), r); err != nil {
			t.Fatal(err)
		}
		timer.Sleep(10 * time.Minute)
		synctest.Wait()
		if calls != 3 {
			t.Fatal("third periodic sweep did not start", calls)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal("observer failed to cancel and join sweeping", err)
		}
	})
}

func TestCheckpointCleanupFailureEventuallyReleasesCollection(t *testing.T) {
	for _, mode := range []string{"deadline", "absent", "historical", "collected"} {
		t.Run(mode, func(t *testing.T) { checkCheckpointRelease(t, mode) })
	}
}

func checkCheckpointRelease(t *testing.T, mode string) {
	t.Helper()
	f, tr, dir := checkpointCollection(t, mode)
	tr.plan.Entries[0].HoldArmed = true
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if tr.settled {
			break
		}
		_ = attemptCheckpointCollection(t, f, tr, mode)
		if !tr.archiveRetryAt.IsZero() {
			f.clock.SetTime(tr.archiveRetryAt)
		}
	}
	if !tr.settled {
		t.Fatal("checkpoint failure retained collection forever")
	}
	if mode == "deadline" || mode == "collected" {
		w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
		if err != nil || slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) {
			t.Fatal("checkpoint failure retained finalizer", err)
		}
	}
	if !strings.Contains(f.output.String(), "checkpoint") || !strings.Contains(f.output.String(), "WARN") {
		t.Fatal("release did not record a checkpoint warning", f.output.String())
	}
}

func attemptCheckpointCollection(t *testing.T, f deadlineTrial, tr *tracking, mode string) error {
	t.Helper()
	if mode != "collected" {
		return settleCheckpointCollection(t, f, tr)
	}
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return f.executor.settleArchive(t.Context(), tr, w)
}

func TestCheckpointUnarmedMissingRunRetiresDespiteUnsafeDirectory(t *testing.T) {
	f, tr, dir := checkpointCollection(t, "absent")
	// This unrelated run never owned a checkpoint, even though other private
	// state exists in an unhealthy directory.
	tr.binding.RunID = "never-assisted"
	tr.plan.Entries[0].HoldArmed = false
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	tr.archiveOnly = false
	if err := f.executor.adoptionFailed(t.Context(), tr, ErrAbsent{}); err != nil {
		t.Fatal("ordinary native loss blocked on checkpoint storage", err)
	}
	f.executor.observationSucceeded(t.Context(), tr)
	if f.executor.tracked[f.name] == tr {
		t.Fatal("ordinary run retained after native loss")
	}
}

func TestCheckpointUnarmedRunNeverWaitsForBrokenStorage(t *testing.T) {
	for _, mode := range []string{"deadline", "absent", "historical", "collected", "native-loss", "foreign", "retirement"} {
		t.Run(mode, func(t *testing.T) { checkUnarmedCheckpointRelease(t, mode) })
	}
}

func checkUnarmedCheckpointRelease(t *testing.T, mode string) {
	t.Helper()
	f, tr, dir := checkpointCollection(t, mode)
	tr.plan.Entries[0].HoldArmed = false
	if err := os.Rename(dir, dir+"-unavailable"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if slices.Contains([]string{"native-loss", "foreign", "retirement"}, mode) {
		attemptCheckpointRetirement(t, f, tr, mode)
		return
	}
	if err := attemptCheckpointCollection(t, f, tr, mode); err != nil || !tr.settled {
		t.Fatal("ordinary cleanup blocked on checkpoint failure", err)
	}
}

func attemptCheckpointRetirement(t *testing.T, f deadlineTrial, tr *tracking, mode string) {
	t.Helper()
	cause := error(ErrAbsent{})
	if mode == "foreign" {
		cause = &nativebinding.Refusal{}
	}
	if mode != "retirement" {
		if err := f.executor.adoptionFailed(t.Context(), tr, cause); err != nil {
			t.Fatal("ordinary native loss blocked on checkpoint failure", err)
		}
	}
	tr.lost = true
	f.executor.observationSucceeded(t.Context(), tr)
	if f.executor.tracked[f.name] == tr {
		t.Fatal("ordinary run retained on checkpoint failure")
	}
}

func TestCheckpointAssistedNativeLossReleasesAfterRetries(t *testing.T) {
	for _, mode := range []string{"native-loss", "foreign", "retirement"} {
		t.Run(mode, func(t *testing.T) { checkAssistedCheckpointLoss(t, mode) })
	}
}

func checkAssistedCheckpointLoss(t *testing.T, mode string) {
	t.Helper()
	f, directory := checkpointFixture(t)
	var output bytes.Buffer
	f.e.config.Logger = slog.New(slog.NewJSONHandler(&output, nil))
	// This fixture has sealed assistance metadata and no armed plan entries,
	// like an assisted successor whose remaining steps are unarmed.
	tr := &tracking{binding: f.binding, completed: true}
	f.e.tracked[f.binding.Workflow.Name] = tr
	if err := os.Chmod(directory, 0755); err != nil {
		t.Fatal(err)
	}
	for attempt := range 3 {
		attemptAssistedCheckpointLoss(t, f.e, tr, mode)
		tracked := f.e.tracked[f.binding.Workflow.Name] == tr
		if tracked != (attempt < 2) {
			t.Fatal("assisted native loss did not honor bounded cleanup", attempt, tracked)
		}
	}
	if strings.Count(output.String(), "assist checkpoint cleanup abandoned") != 1 || strings.Contains(output.String(), "durable fix") {
		t.Fatal("cleanup warning missing, repeated, or contains patch bytes", output.String())
	}
}

func attemptAssistedCheckpointLoss(t *testing.T, e *Executor, tr *tracking, mode string) {
	t.Helper()
	if mode == "retirement" {
		tr.lost = true
	} else {
		cause := error(ErrAbsent{})
		if mode == "foreign" {
			cause = &nativebinding.Refusal{}
		}
		if err := e.adoptionFailed(t.Context(), tr, cause); err != nil {
			return
		}
	}
	e.observationSucceeded(t.Context(), tr)
}
