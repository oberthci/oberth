package testwait

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWriteExecutableHoldsForkLockUntilClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "writer")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	// The FIFO open rendezvous proves the write has begun. More than a pipe's
	// capacity keeps it inside WriteExecutable until this test drains it.
	body := bytes.Repeat([]byte("x"), 1<<20)
	done := make(chan error, 1)
	go func() { done <- WriteExecutable(path, body, 0700) }()
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	unlocked := syscall.ForkLock.TryLock()
	if unlocked {
		syscall.ForkLock.Unlock()
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if unlocked {
		t.Error("executable is open for writing without the fork lock")
	}
	if !bytes.Equal(got, body) {
		t.Error("incomplete write")
	}
	if !syscall.ForkLock.TryLock() {
		t.Fatal("fork lock retained after close")
	}
	syscall.ForkLock.Unlock()
}
