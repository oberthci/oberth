package argojob

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
)

func TestAssistManifestReadRejectsPodFileTypes(t *testing.T) {
	for _, kind := range []string{"symlink", "fifo", "directory", "oversized"} {
		t.Run(kind, func(t *testing.T) { checkManifestFileType(t, kind) })
	}
}

func checkManifestFileType(t *testing.T, kind string) {
	t.Helper()
	r, _ := testHoldRuntime(t)
	r.sourceRoot = t.TempDir()
	env := r.env
	r.env = func(k string) string {
		if k == "OBERTH_HOLD_SOURCE" {
			return "1"
		}
		return env(k)
	}
	path := filepath.Join(r.root, assistpatch.ManifestFile)
	makeManifestFile(t, path, kind)
	done := make(chan *holdOwner, 1)
	go func() {
		c, err := r.configuration()
		if err != nil {
			done <- nil
			return
		}
		done <- newHoldOwner(t.Context(), r, c, 7)
	}()
	t.Cleanup(func() {
		// Unblock a regressed FIFO reader before temporary-file cleanup.
		if kind == "fifo" {
			f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
			if err == nil {
				_ = f.Close()
			}
		}
	})
	select {
	case o := <-done:
		if o == nil || o.manifestErr == nil {
			t.Fatal("pod-controlled file type supplied manifest policy", kind)
		}
		if o.snapshot == nil || o.captureErr != nil {
			t.Fatal("unreadable manifest lost workspace snapshot", o.captureErr)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("pod-controlled manifest blocked hold entry", kind)
	}
}

func makeManifestFile(t *testing.T, path, kind string) {
	t.Helper()
	var err error
	switch kind {
	case "symlink":
		target := filepath.Join(t.TempDir(), "delivered.json")
		raw, encodeErr := assistpatch.Empty().Manifest("run", "commit", "native", "uid").Encode()
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}
		if err = os.WriteFile(target, raw, 0600); err == nil {
			err = os.Symlink(target, path)
		}
	case "fifo":
		err = syscall.Mkfifo(path, 0600)
	case "directory":
		err = os.Mkdir(path, 0700)
	case "oversized":
		err = os.WriteFile(path, []byte(strings.Repeat("x", assistpatch.MaxManifest+1)), 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
}
