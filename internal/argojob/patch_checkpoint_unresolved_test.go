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
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/stateport"
)

type unresolvedCheckpointRuns struct {
	checkpointRuns
	lists int
}

func (r *unresolvedCheckpointRuns) Runs(ctx context.Context, _ stateport.RunFilter) ([]stateport.Run, error) {
	r.lists++
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestUnresolvedCheckpointQuarantinedAfterThreePasses(t *testing.T) {
	f, dir := checkpointFixture(t)
	path := filepath.Join(dir, assistpatch.CheckpointName("patch-run"))
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	runs := &unresolvedCheckpointRuns{checkpointRuns: f.runs}
	f.e.config.Runs = runs
	f.e.config.ObservationTimeout = 50 * time.Millisecond
	var log bytes.Buffer
	f.e.config.Logger = slog.New(slog.NewTextHandler(&log, nil))
	for pass := 1; pass <= 3; pass++ {
		err := f.e.sweepCheckpoints(t.Context())
		if pass < 3 {
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("unresolved lookup did not time out", err)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal("quarantined too early", err)
			}
		} else {
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("invalid checkpoint still consumes capacity", err)
			}
			entries, err := os.ReadDir(filepath.Join(dir, "quarantine"))
			if err != nil || len(entries) != 1 || !strings.Contains(log.String(), "owner unresolved; quarantining") {
				t.Fatal("quarantine evidence missing", entries, err, log.String())
			}
		}
	}
	if runs.lists != 3 {
		t.Fatal("unexpected history lookups", runs.lists)
	}
}

func TestCheckpointResolvedOwnerResetsUnresolvedPasses(t *testing.T) {
	f, _ := checkpointFixture(t)
	name := assistpatch.CheckpointName("patch-run")
	for range 2 {
		if keep, _ := f.e.unresolvedCheckpoint(t.Context(), name, nil); !keep {
			t.Fatal("quarantined early")
		}
	}
	if keep, err := f.e.retainCheckpoint(t.Context(), "", name); err != nil || !keep {
		t.Fatal("live owner unresolved", keep, err)
	}
	if keep, _ := f.e.unresolvedCheckpoint(t.Context(), name, nil); !keep {
		t.Fatal("resolved owner did not reset consecutive passes")
	}
}

func TestValidCheckpointUsesDirectRunLookup(t *testing.T) {
	f, _ := checkpointFixture(t)
	runs := &unresolvedCheckpointRuns{checkpointRuns: f.runs}
	f.e.config.Runs = runs
	if err := f.e.sweepCheckpoints(t.Context()); err != nil {
		t.Fatal(err)
	}
	if runs.lists != 0 {
		t.Fatal("valid checkpoint paged run history", runs.lists)
	}
}
