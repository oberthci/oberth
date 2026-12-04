package assistpatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/serverstate"
)

func TestCheckpointStatePermissionBoundary(t *testing.T) {
	for _, directory := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "state")
		if directory {
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		for _, mode := range []os.FileMode{0600, 0640, 0660, 0610, 0644, 0664} {
			if directory {
				mode |= os.ModeSetgid | 0110
			}
			checkCheckpointPermissions(t, path, mode, directory)
		}
	}
}

func checkCheckpointPermissions(t *testing.T, path string, mode os.FileMode, directory bool) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	stat.Gid = uint32(os.Getegid())
	want := mode.Perm()&0007 == 0 && (directory || mode.Perm()&0010 == 0)
	if serverstate.Safe(info, directory) != want {
		t.Fatal("server group permission boundary", directory, mode)
	}
	stat.Gid++
	if serverstate.Safe(info, directory) != (mode.Perm()&0077 == 0) {
		t.Fatal("foreign group permission boundary", directory, mode)
	}
	stat.Uid++
	if serverstate.Safe(info, directory) {
		t.Fatal("foreign owner accepted", directory, mode)
	}
}

func TestCheckpointSweepLookupFailureAndCancellationRetainBytes(t *testing.T) {
	c := privateCheckpoints(t)
	r := checkpointRecord(t, "run", "private\n")
	if err := c.Save(t.Context(), EmptyChain(), r); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"lookup", "canceled"} {
		ctx, cancel := context.WithCancel(t.Context())
		if mode == "canceled" {
			cancel()
		}
		err := c.Sweep(ctx, func(context.Context, string, string) (bool, error) {
			return false, errors.New("lookup failed")
		})
		cancel()
		if err == nil {
			t.Fatal("sweep hid lookup failure or cancellation", mode)
		}
		if _, err := c.Load(t.Context(), "run", r.Manifest.Chain); err != nil {
			t.Fatal("sweep discarded unconfirmed bytes", mode, err)
		}
	}
	if err := c.Sweep(t.Context(), func(context.Context, string, string) (bool, error) { return false, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Load(t.Context(), "run", r.Manifest.Chain); err == nil {
		t.Fatal("retry retained obsolete checkpoint")
	}
}

func TestCheckpointSweepKeepsLinksAndUnownedFiles(t *testing.T) {
	c := privateCheckpoints(t)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(c.directory, CheckpointName("run"))); err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(c.directory, "unowned")
	if err := os.WriteFile(unknown, nil, 0600); err != nil {
		t.Fatal(err)
	}
	err := c.Sweep(t.Context(), func(context.Context, string, string) (bool, error) {
		t.Fatal("sweep followed a link")
		return false, nil
	})
	if err != nil {
		t.Fatal("sweep failed on a symlink", err)
	}
	for _, path := range []string{outside, unknown, filepath.Join(c.directory, CheckpointName("run"))} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatal("sweep removed a target or unowned file", err)
		}
	}
}

func TestCheckpointSweepRemovesLegacyQuarantine(t *testing.T) {
	c := privateCheckpoints(t)
	dir := filepath.Join(c.directory, "quarantine")
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "checkpoint"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := c.Sweep(t.Context(), func(context.Context, string, string) (bool, error) {
		t.Fatal("quarantine caused an owner lookup")
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("legacy quarantine remains after sweep", err)
	}
	if body, err := os.ReadFile(outside); err != nil || string(body) != "keep" {
		t.Fatal("quarantine cleanup followed a link", err)
	}
	if err := c.Save(t.Context(), EmptyChain(), checkpointRecord(t, "run", "fix\n")); err != nil {
		t.Fatal("cleanup did not restore checkpoint saves", err)
	}
}
