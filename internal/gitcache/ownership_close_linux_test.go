package gitcache

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// dup holds the same open file description as a concurrent fork before exec
// closes CLOEXEC descriptors. Keep it open across orderly cache shutdown.
func TestCacheCloseReleasesRootWithInheritedDescriptor(t *testing.T) {
	c, err := New(t.Context(), Config{Root: t.TempDir(), Scratch: t.TempDir(), Binary: "/usr/bin/git"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	fd, err := unix.Dup(int(c.rootLock.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	inherited := os.NewFile(uintptr(fd), "inherited cache owner")
	defer func() { _ = inherited.Close() }()
	if other, err := ownRoot(c.config.Root); err == nil {
		_ = other.Close()
		t.Fatal("root ownership was not exclusive before shutdown")
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	owner, err := ownRoot(c.config.Root)
	if err != nil {
		t.Fatal("orderly close left root owned by an inherited descriptor", err)
	}
	defer func() { _ = owner.Close() }()
	if other, err := ownRoot(c.config.Root); err == nil {
		_ = other.Close()
		t.Fatal("restart did not regain exclusive root ownership")
	}
}
