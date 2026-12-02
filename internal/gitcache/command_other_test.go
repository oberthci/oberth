//go:build !linux

package gitcache

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Native cache ownership requires Linux child subreapers and parent-death signals.
func TestNativeProcessRefusesUnsupportedPlatform(t *testing.T) {
	path := filepath.Join(t.TempDir(), "started")
	err := runOwned(t.Context(), exec.Command("touch", path))
	var refusal *RefusalError
	if !errors.As(err, &refusal) || refusal.Field != "process platform" {
		t.Fatal("unsupported process ownership was admitted", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unsupported process ownership started Git", err)
	}
	c, err := New(t.Context(), Config{Root: t.TempDir(), Scratch: t.TempDir(), Binary: "/uncontacted/git"})
	if c != nil || !errors.As(err, &refusal) || refusal.Field != "process platform" {
		t.Fatal("unsupported cache ownership was admitted", err)
	}
}
