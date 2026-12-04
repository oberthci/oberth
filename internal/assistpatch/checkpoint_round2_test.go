package assistpatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCheckpointDropMissingDoesNotRequireSafeOrReadableDirectory(t *testing.T) {
	c := privateCheckpoints(t)
	for _, mode := range []os.FileMode{0755, 0100} {
		if err := os.Chmod(c.directory, mode); err != nil {
			t.Fatal(err)
		}
		err := c.Drop("never-assisted")
		if restore := os.Chmod(c.directory, 0700); restore != nil {
			t.Fatal(restore)
		}
		if err != nil {
			t.Fatal("missing checkpoint blocked retirement", mode, err)
		}
	}
}

func TestCheckpointSweepLookupDoesNotBlockSaveOrLoad(t *testing.T) {
	c := privateCheckpoints(t)
	first := checkpointRecord(t, "run", "first\n")
	next := checkpointRecord(t, "run", "next\n")
	if err := c.Save(t.Context(), EmptyChain(), first); err != nil {
		t.Fatal(err)
	}
	lookup, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- c.Sweep(t.Context(), func(context.Context, string) (bool, error) {
			close(lookup)
			<-release
			return false, nil
		})
	}()
	<-lookup
	saved := make(chan error, 1)
	go func() {
		_, err := c.Load(t.Context(), "run", first.Manifest.Chain)
		if err == nil {
			err = c.Save(t.Context(), first.Manifest.Chain, next)
		}
		saved <- err
	}()
	select {
	case err := <-saved:
		close(release)
		if sweepErr := <-done; err != nil || sweepErr != nil {
			t.Fatal(err, sweepErr)
		}
	case <-time.After(time.Second):
		close(release)
		<-done
		<-saved
		t.Fatal("network lookup held the checkpoint mutex")
	}
	if _, err := c.Load(t.Context(), "run", next.Manifest.Chain); err != nil {
		t.Fatal("stale lookup removed a newly saved checkpoint", err)
	}
}

func TestCheckpointSweepQuarantinesInvalidFilesAndReclaimsCapacity(t *testing.T) {
	for _, mode := range []string{"corrupt", "oversized", "symlink", "permissions", "directory", "wrong-run"} {
		t.Run(mode, func(t *testing.T) { checkCheckpointQuarantine(t, mode) })
	}
}

func checkCheckpointQuarantine(t *testing.T, mode string) {
	t.Helper()
	c := privateCheckpoints(t)
	path := filepath.Join(c.directory, checkpointName("bad-run"))
	makeQuarantineCandidate(t, c, mode)
	lookups := 0
	for range 2 {
		if err := c.Sweep(t.Context(), func(context.Context, string) (bool, error) {
			lookups++
			return true, nil
		}); err != nil {
			t.Fatal("quarantine left recovery retrying", err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(c.directory, "quarantine"))
	if err != nil || len(entries) != 1 || lookups != 0 {
		t.Fatal("invalid checkpoint not isolated", entries, lookups, err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("quarantined checkpoint remains recoverable", err)
	}
	// Quarantine size and entries must not consume the live checkpoint cap.
	fillCheckpoints(t, filepath.Join(c.directory, "quarantine"), "bytes")
	if err := c.Save(t.Context(), EmptyChain(), checkpointRecord(t, "new-run", "fix\n")); err != nil {
		t.Fatal("quarantine consumes checkpoint capacity", err)
	}
}

func makeQuarantineCandidate(t *testing.T, c *Checkpoints, mode string) {
	t.Helper()
	path := filepath.Join(c.directory, checkpointName("bad-run"))
	switch mode {
	case "permissions":
		if err := os.WriteFile(path, nil, 0000); err != nil {
			t.Fatal(err)
		}
	case "directory":
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	case "wrong-run":
		r := checkpointRecord(t, "different-run", "private\n")
		if err := c.Save(t.Context(), EmptyChain(), r); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(c.directory, checkpointName("different-run")), path); err != nil {
			t.Fatal(err)
		}
	default:
		setInvalidCheckpoint(t, path, mode)
	}
}

func TestCheckpointSweepContinuesAfterTimedOutOwner(t *testing.T) {
	c := privateCheckpoints(t)
	for _, run := range []string{"first", "second"} {
		if err := c.Save(t.Context(), EmptyChain(), checkpointRecord(t, run, "fix\n")); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	blocked := ""
	if err := c.Sweep(ctx, func(_ context.Context, run string) (bool, error) {
		blocked = run
		cancel()
		return true, ctx.Err()
	}); !errors.Is(err, context.Canceled) {
		t.Fatal("lookup cancellation lost", err)
	}
	next := ""
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	_ = c.Sweep(ctx, func(_ context.Context, run string) (bool, error) {
		next = run
		cancel()
		return true, ctx.Err()
	})
	if next == "" || next == blocked {
		t.Fatal("slow owner starves other checkpoint candidates", blocked, next)
	}
}
