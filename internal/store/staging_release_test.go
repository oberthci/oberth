package store

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestStagingParentReleaseWithInheritedDescriptor(t *testing.T) {
	parent := t.TempDir()
	owner, err := lockParent(parent)
	requireOK(t, err)
	defer owner.Close()
	// fork duplicates the open file description before close-on-exec runs.
	fd, err := unix.Dup(int(owner.Fd()))
	requireOK(t, err)
	inherited := os.NewFile(uintptr(fd), parent)
	defer inherited.Close()
	if competing, err := lockParent(parent); err == nil {
		_ = competing.Close()
		t.Fatal("active snapshot lost its parent lock")
	}
	requireOK(t, owner.Close())
	retry, err := lockParent(parent)
	if err != nil {
		t.Fatal("completed snapshot still locked by inherited descriptor", err)
	}
	requireOK(t, inherited.Close())
	if competing, err := lockParent(parent); err == nil {
		_ = competing.Close()
		t.Fatal("closing inherited descriptor released the next owner")
	}
	requireOK(t, retry.Close())
}
