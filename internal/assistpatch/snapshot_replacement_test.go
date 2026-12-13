package assistpatch

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestSnapshotReplacementCannotBlock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err = syscall.Mkfifo(p, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := fileStamp(ctx, p, info); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accepted replacement")
		}
	case <-time.After(time.Second):
		go func() {
			f, e := os.OpenFile(p, os.O_WRONLY, 0)
			if e == nil {
				_ = f.Close()
			}
		}()
		<-done
		t.Fatal("regular-file-to-FIFO replacement blocked past context deadline")
	}
}
