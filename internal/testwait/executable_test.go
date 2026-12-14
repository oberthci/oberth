package testwait

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWriteExecutablePreservesFileSemanticsAndReleasesLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "script")
	for _, mode := range []os.FileMode{0700, 0755, 0555} {
		t.Run(mode.String(), func(t *testing.T) {
			name := path + mode.String()
			body := []byte("#!/bin/sh\nexit 0\n")
			if err := WriteExecutable(name, body, mode); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(name)
			if err != nil || string(got) != string(body) {
				t.Fatal("executable contents", string(got), err)
			}
			info, err := os.Stat(name)
			if err != nil || info.Mode().Perm() != mode {
				t.Fatal("executable permissions", info, err)
			}
		})
	}
	if err := WriteExecutable(filepath.Join(path, "missing"), nil, 0700); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("write error", err)
	}
	if !syscall.ForkLock.TryLock() {
		t.Fatal("writer retained fork lock")
	}
	syscall.ForkLock.Unlock()
}

func TestWriteExecutableTruncatesWithoutReplacing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "script")
	if err := WriteExecutable(path, []byte("old content"), 0700); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteExecutable(path, []byte("new"), 0755); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || after.Mode().Perm() != 0700 || after.Size() != 3 {
		t.Fatal("rewrite must preserve inode and mode and truncate", after, err)
	}
}
