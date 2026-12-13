package assistpatch

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func checkpointRecord(t *testing.T, run, body string) Recovery {
	t.Helper()
	f := File{Data: []byte(body)}
	s, err := Empty().Fold(1, Capture{Changes: map[string]Change{"file": {File: f}}}, map[string]File{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return Recovery{Manifest: s.Manifest(run, "commit", "native", "pod"), Files: s.Overlay}
}

func TestCheckpointsWriteAheadAndRestart(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "checkpoints")
	c := NewCheckpoints(directory)
	first := checkpointRecord(t, "run", "first\n")
	second := checkpointRecord(t, "run", "second\n")
	third := checkpointRecord(t, "run", "third\n")
	for _, r := range []Recovery{first, second, third, third} {
		// Only first is committed in history. Failed candidates must never
		// overwrite it, accumulate versions or authorize their own recovery.
		if err := c.Save(t.Context(), first.Manifest.Chain, r); err != nil {
			t.Fatal(err)
		}
	}
	c = NewCheckpoints(directory)
	for _, r := range []Recovery{first, third} {
		got, err := c.Load(t.Context(), "run", r.Manifest.Chain)
		if r.Manifest.Chain != first.Manifest.Chain {
			r.SealedFormats = map[string]PatchFormat{first.Manifest.Chain: first.Manifest.PatchFormat}
		}
		if err != nil || !reflect.DeepEqual(got, r) {
			t.Fatal("restart lost a bounded checkpoint", got, err)
		}
	}
	if _, err := c.Load(t.Context(), "run", second.Manifest.Chain); err == nil {
		t.Fatal("obsolete candidate retained")
	}
	assertCheckpointModes(t, directory)
	if err := c.Drop("run"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Load(t.Context(), "run", first.Manifest.Chain); err == nil {
		t.Fatal("dropped checkpoint recovered")
	}
}

func assertCheckpointModes(t *testing.T, directory string) {
	t.Helper()
	for _, path := range []string{directory, filepath.Join(directory, CheckpointName("run"))} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(0600)
		if path == directory {
			want = 0700
		}
		if info.Mode().Perm() != want {
			t.Fatal("checkpoint is not private", info.Mode())
		}
	}
}

func TestCheckpointsRefuseInvalidFiles(t *testing.T) {
	for _, mode := range []string{"corrupt", "oversized", "symlink", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			c := privateCheckpoints(t)
			r := checkpointRecord(t, "run", "private\n")
			path := filepath.Join(c.directory, CheckpointName("run"))
			setInvalidCheckpoint(t, path, mode)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "canceled" {
				cancel()
			}
			if err := c.Save(ctx, EmptyChain(), r); err == nil {
				t.Fatal("invalid checkpoint accepted")
			}
			if _, err := c.Load(ctx, "run", r.Manifest.Chain); err == nil {
				t.Fatal("invalid checkpoint recovered")
			}
		})
	}
}

func TestCheckpointsGlobalBoundsAndOrphanCleanup(t *testing.T) {
	for _, mode := range []string{"bytes", "runs", "orphan"} {
		t.Run(mode, func(t *testing.T) {
			c := privateCheckpoints(t)
			fillCheckpoints(t, c.directory, mode)
			err := c.Save(t.Context(), EmptyChain(), checkpointRecord(t, "run", "fix\n"))
			if (err == nil) != (mode == "orphan") {
				t.Fatal("checkpoint bound/cleanup failed", err)
			}
			if mode == "orphan" {
				if _, err := os.Stat(filepath.Join(c.directory, ".checkpoint-orphan")); !os.IsNotExist(err) {
					t.Fatal("abandoned temporary checkpoint retained", err)
				}
			}
		})
	}
}

func fillCheckpoints(t *testing.T, directory, mode string) {
	t.Helper()
	if mode == "orphan" {
		if err := os.WriteFile(filepath.Join(directory, ".checkpoint-orphan"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	count, size := 1, int64(GlobalBytes)
	if mode == "runs" {
		count, size = 256, 0
	}
	for i := 0; i < count; i++ {
		f, err := os.CreateTemp(directory, "occupied-")
		if err != nil {
			t.Fatal(err)
		}
		err = f.Truncate(size)
		closed := f.Close()
		if err != nil || closed != nil {
			t.Fatal(err, closed)
		}
	}
}

func privateCheckpoints(t *testing.T) *Checkpoints {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	return NewCheckpoints(directory)
}

func setInvalidCheckpoint(t *testing.T, path, mode string) {
	t.Helper()

	switch mode {
	case "corrupt":
		if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
	case "oversized":
		if err := os.WriteFile(path, []byte(strings.Repeat("x", checkpointBytesLimit+1)), 0600); err != nil {
			t.Fatal(err)
		}
	case "symlink":
		if err := os.Symlink(filepath.Join(t.TempDir(), "outside"), path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckpointsSurviveVolumeGroupPermissions(t *testing.T) {
	for _, mode := range []os.FileMode{0770, os.ModeSetgid | 0770} {
		t.Run(mode.String(), func(t *testing.T) {
			checkCheckpointVolumeGroup(t, mode)
		})
	}
}

func checkCheckpointVolumeGroup(t *testing.T, mode os.FileMode) {
	t.Helper()
	c := privateCheckpoints(t)
	r := checkpointRecord(t, "run", "private fix\n")
	if err := c.Save(t.Context(), EmptyChain(), r); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{c.directory, filepath.Join(c.directory, CheckpointName("run"))} {
		if err := os.Chown(path, -1, os.Getegid()); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(c.directory, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(c.directory, CheckpointName("run")), 0660); err != nil {
		t.Fatal(err)
	}
	c = NewCheckpoints(c.directory)
	if got, err := c.Load(t.Context(), "run", r.Manifest.Chain); err != nil || !reflect.DeepEqual(got, r) {
		t.Fatal("volume group blocked checkpoint recovery", got, err)
	}
	if err := c.Save(t.Context(), r.Manifest.Chain, r); err != nil {
		t.Fatal("volume group blocked checkpoint save", err)
	}
	info, err := os.Stat(filepath.Join(c.directory, CheckpointName("run")))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("checkpoint write did not remain private", info, err)
	}
	if err := c.Drop("run"); err != nil {
		t.Fatal("volume group blocked checkpoint cleanup", err)
	}
}
