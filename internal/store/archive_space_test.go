package store

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestExtractDatabaseChecksSpaceBeforeCopy(t *testing.T) {
	t.Parallel()
	for _, anonymous := range []bool{false, true} {
		for _, short := range []int64{0, 1} {
			checkArchiveSpace(t, anonymous, short)
		}
	}
}

func checkArchiveSpace(t *testing.T, anonymous bool, short int64) {
	t.Helper()
	parent := t.TempDir()
	path := filepath.Join(parent, "oberth.sqlite")
	var file *os.File
	var guard spaceGuard
	if anonymous {
		var cleanup func() error
		var err error
		file, guard, cleanup, err = anonymousInspection(parent, stateport.Options{})
		requireOK(t, err)
		t.Cleanup(func() { requireOK(t, cleanup()) })
	} else {
		var err error
		file, err = os.Create(path)
		requireOK(t, err)
		t.Cleanup(func() { requireOK(t, file.Close()) })
		guard = spaceGuard{parent: parent, path: path, free: freeBytes}
	}
	// This must work after anonymousInspection has unlinked its stage too.
	_, err := guard.free(guard.parent)
	requireOK(t, err)
	const size = int64(4096)
	const needed = size + (256 << 20) + (64 << 10)
	calls := 0
	guard.free = func(path string) (int64, error) {
		calls++
		if path != guard.parent {
			t.Fatal("space checked on the wrong filesystem", path)
		}
		return needed - short, nil
	}
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	requireOK(t, writer.WriteHeader(archiveHeader("oberth.sqlite", size)))
	_, err = io.CopyN(writer, strings.NewReader(strings.Repeat("x", int(size))), size)
	requireOK(t, err)
	requireOK(t, writer.Close())
	_, err = extractDatabase(t.Context(), tar.NewReader(&archive), archiveInspection{database: file, space: guard}, stateport.HardMaxBytes)
	info, statErr := file.Stat()
	requireOK(t, statErr)
	if calls != 1 {
		t.Fatal("space guard was not checked before copying", calls)
	}
	if short == 0 {
		requireOK(t, err)
		if info.Size() != size {
			t.Fatal("archive was not copied at the exact space boundary", info.Size())
		}
		return
	}
	requireCode(t, err, publicerr.Unavailable)
	refusal := publicerr.Classify(err)
	if refusal.Reason() != "snapshot space is insufficient" || !strings.Contains(refusal.Detail, "Available") || !strings.Contains(refusal.Detail, "required") || info.Size() != 0 {
		t.Fatal("space refusal was lost or database bytes were written", refusal, info.Size())
	}
}
