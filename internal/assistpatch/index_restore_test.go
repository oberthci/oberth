package assistpatch

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestGitIndexRestoreReplacesWithoutFollowing(t *testing.T) {
	for _, kind := range []string{"file", "symlink", "directory", "hardlink", "missing"} {
		t.Run(kind, func(t *testing.T) { checkIndexReplacement(t, kind) })
	}
}

func checkIndexReplacement(t *testing.T, kind string) {
	t.Helper()
	root, outside := t.TempDir(), t.TempDir()
	delivered := []byte("opaque delivered index\x00\xff")
	put(t, root, ".git/index", delivered)
	put(t, outside, "target", []byte("external sentinel"))
	saved, err := SaveGitIndex(t.Context(), root)
	if err != nil || saved.Digest != sourcecontract.Digest(delivered) {
		t.Fatal("index was not saved with its sha256", saved, err)
	}
	path, target := filepath.Join(root, ".git/index"), filepath.Join(outside, "target")
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	replaceHeldIndex(t, kind, path, target)
	// A lock directory containing a link must also be removed without traversal.
	put(t, root, ".git/index.lock/stale", nil)
	if err = os.Symlink(outside, filepath.Join(root, ".git/index.lock/external")); err != nil {
		t.Fatal(err)
	}
	if err = saved.Restore(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	assertRestoredIndex(t, root, delivered)
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "external sentinel" {
		t.Fatal("restore followed a link", string(got), err)
	}
}

func replaceHeldIndex(t *testing.T, kind, path, target string) {
	t.Helper()
	var err error
	switch kind {
	case "file":
		err = os.WriteFile(path, []byte("changed index"), 0644)
	case "symlink":
		err = os.Symlink(target, path)
	case "directory":
		put(t, path, "nested/file", []byte("changed"))
		err = os.Symlink(filepath.Dir(target), filepath.Join(path, "external"))
	case "hardlink":
		err = os.Link(target, path)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func assertRestoredIndex(t *testing.T, root string, delivered []byte) {
	t.Helper()
	path := filepath.Join(root, ".git/index")
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, delivered) {
		t.Fatal("delivered bytes were not restored", got, err)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatal("index is not a regular file", info, err)
	}
	if _, err = os.Lstat(filepath.Join(root, ".git/index.lock")); !os.IsNotExist(err) {
		t.Fatal("stale lock survived", err)
	}
	entries, err := os.ReadDir(filepath.Join(root, ".git"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "index" {
		t.Fatal("restore leaked temporary files", entries, err)
	}
}

func TestGitIndexRestoreRenamesInsteadOfTruncating(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".git/index", []byte("delivered"))
	saved, err := SaveGitIndex(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, ".git/index", []byte("held index"))
	old, err := os.Open(filepath.Join(root, ".git/index"))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err = saved.Restore(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(old)
	if err != nil || string(data) != "held index" {
		t.Fatal("restore wrote through the existing inode", string(data), err)
	}
}

func TestGitIndexRestoreSymlinkRenameRace(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	put(t, root, ".git/index", []byte("delivered"))
	put(t, outside, "target", []byte("external sentinel"))
	saved, err := SaveGitIndex(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	swap, result, done := make(chan struct{}), make(chan error), make(chan struct{})
	go func() {
		defer close(done)
		for range swap {
			link := filepath.Join(root, "replacement")
			err := os.Symlink(filepath.Join(outside, "target"), link)
			if err == nil {
				err = os.Rename(link, filepath.Join(root, ".git/index"))
			}
			result <- err
		}
	}()
	defer func() { close(swap); <-done }()
	for range 32 {
		swap <- struct{}{}
		restoreErr := saved.Restore(t.Context(), root)
		swapErr := <-result
		if restoreErr != nil || swapErr != nil {
			t.Fatal("rename race failed", restoreErr, swapErr)
		}
	}
	if err = saved.Restore(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	assertRestoredIndex(t, root, []byte("delivered"))
	got, err := os.ReadFile(filepath.Join(outside, "target"))
	if err != nil || string(got) != "external sentinel" {
		t.Fatal("rename race followed a symlink", string(got), err)
	}
}

func TestGitIndexAbsentRestore(t *testing.T) {
	for _, present := range []bool{false, true} {
		root := t.TempDir()
		if present {
			put(t, root, ".git/config", nil)
		}
		saved, err := SaveGitIndex(t.Context(), root)
		if err != nil || saved.present || saved.Digest != "" {
			t.Fatal("missing index was not recorded", saved, err)
		}
		if err = saved.Restore(t.Context(), root); err != nil {
			t.Fatal(err)
		}
		if !present {
			if _, err = os.Lstat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
				t.Fatal("restore created a git directory", err)
			}
		}
		put(t, root, ".git/index/created-in-hold", nil)
		put(t, root, ".git/index.lock", nil)
		if err = saved.Restore(t.Context(), root); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"index", "index.lock"} {
			if _, err = os.Lstat(filepath.Join(root, ".git", name)); !os.IsNotExist(err) {
				t.Fatal("absent index or lock was not removed", name, err)
			}
		}
	}
}

func TestGitMetadataSkipsOnlyIndexAndLock(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".git/config", []byte("delivered"))
	before, err := SnapshotRoot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, ".git/index/arbitrary", []byte("opaque"))
	put(t, root, ".git/index.lock/arbitrary", []byte("opaque"))
	if capture := collectTest(t, root, before); len(capture.Changes) != 0 {
		t.Fatal("index or lock entered the source patch", capture)
	}
	put(t, root, ".git/other/index", []byte("guarded"))
	if _, err := CollectSource(t.Context(), root, before, SourcePolicy{}); err == nil {
		t.Fatal("unrelated metadata was excluded")
	}
}

func TestGitIndexSaveRejectsSpecialFiles(t *testing.T) {
	for _, kind := range []string{"symlink", "directory", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			put(t, root, ".git/config", nil)
			path := filepath.Join(root, ".git/index")
			var err error
			switch kind {
			case "symlink":
				put(t, root, "outside", []byte("not an index"))
				err = os.Symlink(filepath.Join(root, "outside"), path)
			case "directory":
				err = os.Mkdir(path, 0700)
			case "fifo":
				err = syscall.Mkfifo(path, 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = SaveGitIndex(t.Context(), root); err == nil {
				t.Fatal("special file supplied delivered index bytes")
			}
		})
	}
}

func TestGitIndexRestoreHonorsCancellation(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".git/index", []byte("delivered"))
	saved, err := SaveGitIndex(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, ".git/index", []byte("held"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := saved.Restore(ctx, root); err == nil {
		t.Fatal("canceled restore succeeded")
	}
	data, err := os.ReadFile(filepath.Join(root, ".git/index"))
	if err != nil || string(data) != "held" {
		t.Fatal("canceled restore changed the index", string(data), err)
	}
}
