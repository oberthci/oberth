package assistpatch

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/utils/clock"
)

func TestCheckpointSweepUnreadableLiveRunSurvives(t *testing.T) {
	c := privateCheckpoints(t)
	r := checkpointRecord(t, "live", "reviewed fix\n")
	if err := c.Save(t.Context(), EmptyChain(), r); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(c.directory, CheckpointName("live"))
	if err := os.Chmod(path, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0600) })
	if f, err := os.Open(path); err == nil {
		_ = f.Close()
		t.Skip("host permits opening mode 0000 files")
	}
	_ = c.Sweep(t.Context(), func(context.Context, string, string) (bool, error) { return true, nil })
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal("sweep moved an unreadable live checkpoint", err)
	}
	if _, err := NewCheckpoints(c.directory).Load(t.Context(), "live", r.Manifest.Chain); err != nil {
		t.Fatal("restored permissions did not restore reviewed bytes", err)
	}
}

func TestCheckpointSweepInvalidLiveRunSurvives(t *testing.T) {
	for _, mode := range []string{"corrupt", "wrong-run"} {
		t.Run(mode, func(t *testing.T) {
			c := privateCheckpoints(t)
			makeQuarantineCandidate(t, c, mode)
			path := filepath.Join(c.directory, CheckpointName("bad-run"))
			lookups := 0
			if err := c.Sweep(t.Context(), func(_ context.Context, run, name string) (bool, error) {
				lookups++
				if run != "" || name != filepath.Base(path) {
					t.Fatal("invalid contents supplied an owner", run, name)
				}
				return true, nil
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); err != nil || lookups != 1 {
				t.Fatal("sweep moved a live invalid checkpoint", err, lookups)
			}
		})
	}
}

func TestCheckpointSweepPrunesQuarantineAfterSevenDays(t *testing.T) {
	c := privateCheckpoints(t)
	dir := filepath.Join(c.directory, quarantineDirectory)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := (clock.RealClock{}).Now()
	for _, name := range []string{"old", "fresh"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if name == "old" {
			before := now.Add(-8 * 24 * time.Hour)
			if err := os.Chtimes(path, before, before); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := c.Sweep(t.Context(), func(context.Context, string, string) (bool, error) { return false, nil }); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "fresh" {
		t.Fatal("quarantine retention did not expire only old entries", entries, err)
	}
}

// The first three checks cover snapshot setup, its one entry, and the sweep
// loop. The fourth pauses the real contextReader before its first file read.
type checkpointReadBarrier struct {
	context.Context
	checks  atomic.Int32
	reading chan struct{}
	release chan struct{}
}

func (c *checkpointReadBarrier) Err() error {
	if c.checks.Add(1) == 4 {
		close(c.reading)
		<-c.release
	}
	return c.Context.Err()
}

func TestCheckpointSweepReadDoesNotBlockSaveOrLoad(t *testing.T) {
	c := privateCheckpoints(t)
	first := checkpointRecord(t, "run", "first\n")
	next := checkpointRecord(t, "run", "next\n")
	if err := c.Save(t.Context(), EmptyChain(), first); err != nil {
		t.Fatal(err)
	}
	ctx := &checkpointReadBarrier{Context: t.Context(), reading: make(chan struct{}), release: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- c.Sweep(ctx, func(context.Context, string, string) (bool, error) { return false, nil })
	}()
	<-ctx.reading
	if !c.mu.TryLock() {
		close(ctx.release)
		<-done
		t.Fatal("checkpoint read held the storage mutex")
	}
	c.mu.Unlock()
	_, err := c.Load(t.Context(), "run", first.Manifest.Chain)
	if err == nil {
		err = c.Save(t.Context(), first.Manifest.Chain, next)
	}
	close(ctx.release)
	if sweepErr := <-done; err != nil || sweepErr != nil {
		t.Fatal(err, sweepErr)
	}
	if _, err := c.Load(t.Context(), "run", next.Manifest.Chain); err != nil {
		t.Fatal("stale read removed a newly saved checkpoint", err)
	}
}

func TestCheckpointSweepRechecksInPlaceChanges(t *testing.T) {
	for _, mode := range []string{"inode", "size", "mtime"} {
		t.Run(mode, func(t *testing.T) {
			c := privateCheckpoints(t)
			r := checkpointRecord(t, "run", "reviewed fix\n")
			if err := c.Save(t.Context(), EmptyChain(), r); err != nil {
				t.Fatal(err)
			}
			err := c.Sweep(t.Context(), func(context.Context, string, string) (bool, error) {
				changeCheckpointIdentity(t, c, mode)
				return false, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Load(t.Context(), "run", r.Manifest.Chain); err != nil {
				t.Fatal("sweep removed a changed checkpoint", err)
			}
		})
	}
}

func changeCheckpointIdentity(t *testing.T, c *Checkpoints, mode string) {
	t.Helper()
	path := filepath.Join(c.directory, CheckpointName("run"))
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mtime := info.ModTime()
	switch mode {
	case "inode":
		if err := os.WriteFile(path+"-replacement", body, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+"-replacement", path); err != nil {
			t.Fatal(err)
		}
	case "size":
		if err := os.WriteFile(path, append(body, ' '), 0600); err != nil {
			t.Fatal(err)
		}
	case "mtime":
		mtime = mtime.Add(time.Second)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestCheckpointQuarantineRetentionStartsAtQuarantine(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "checkpoints")
	c := NewCheckpoints(directory)
	if err := c.Save(t.Context(), "", checkpointRecord(t, "dead", "x\n")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, CheckpointName("dead"))
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := (clock.RealClock{}).Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	drop := func(context.Context, string, string) (bool, error) { return false, nil }
	for pass := range 2 {
		if err := c.Sweep(t.Context(), drop); err != nil {
			t.Fatal(pass, err)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(directory, "quarantine")); err != nil || len(entries) != 1 {
		t.Fatal("an old checkpoint lost its quarantine evidence on the next pass", len(entries), err)
	}
}
