package gitcache

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHookIdentityBounds(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "hook")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0700)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxHookBytes); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	h := &trustedHook{}
	if err := h.check(path); err != nil {
		t.Fatal("maximum size hook refused", err)
	}
	stamp := h.info.ModTime()
	if err := os.Truncate(path, maxHookBytes+1); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := h.check(path); err == nil {
		t.Fatal("oversize edit accepted")
	}
	if err := (&trustedHook{}).check(path); err == nil {
		t.Fatal("oversize startup hook accepted")
	}
	if err := os.Truncate(path, maxHookBytes-1); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := h.check(path); err == nil {
		t.Fatal("changed size passed the cheap check")
	}
}
