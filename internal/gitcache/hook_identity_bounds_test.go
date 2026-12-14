package gitcache

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
)

// The hook may be any size at startup (race-built test binaries exceed 256 MiB);
// afterwards a changed size is refused before hashing.
func TestHookIdentityBounds(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "hook")
	if err := testwait.WriteExecutable(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	h := &trustedHook{}
	if err := h.check(path); err != nil {
		t.Fatal("startup hook refused", err)
	}
	stamp := h.info.ModTime()
	for _, size := range []int64{h.info.Size() + 1, h.info.Size() - 1} {
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		if err := h.check(path); err == nil {
			t.Fatal("changed size passed the cheap check", size)
		}
	}
}
