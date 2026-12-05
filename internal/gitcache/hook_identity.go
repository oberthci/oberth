package gitcache

import (
	"crypto/sha256"
	"io"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

type trustedHook struct {
	mu     sync.Mutex
	digest [sha256.Size]byte
	info   os.FileInfo
}

// Leave room for the unstripped server executable while bounding every read.
const maxHookBytes int64 = 256 << 20

// The configured hook is trusted at startup. Size and mtime can reject changes
// cheaply, but matching metadata never proves matching bytes: even ctime and
// inode can survive an edit. Every accepted check hashes the bounded content.
func (h *trustedHook) check(path string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	var digest [sha256.Size]byte
	f, err := os.Open(path)
	if err != nil {
		return hookUnavailable(err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return hookUnavailable(err)
	}
	if !h.matchesMetadata(path, info) {
		return hookUnavailable(nil)
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, maxHookBytes+1))
	if err != nil || n != info.Size() {
		return hookUnavailable(err)
	}
	copy(digest[:], hash.Sum(nil))
	after, err := f.Stat()
	if err != nil || !sameHookFile(info, after) {
		return hookUnavailable(err)
	}
	if h.info != nil && digest != h.digest {
		return hookUnavailable(nil)
	}
	h.digest, h.info = digest, after
	return nil
}

func (h *trustedHook) matchesMetadata(path string, info os.FileInfo) bool {
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxHookBytes || unix.Access(path, unix.X_OK) != nil {
		return false
	}
	return h.info == nil || h.info.Size() == info.Size() && h.info.ModTime().Equal(info.ModTime())
}

func sameHookFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.Mode() == b.Mode() &&
		a.ModTime().Equal(b.ModTime()) && hookChangeTime(a).Equal(hookChangeTime(b))
}

func (c *Cache) checkHook() error { return c.hookIdentity.check(c.config.HookBinary) }

type hookFailure struct{ cause error }

func (e *hookFailure) Error() string {
	message := reasonHook + ". " + remedyHook
	if e.cause != nil {
		message += " " + e.cause.Error()
	}
	return message
}
func hookUnavailable(cause error) error {
	return unavailable("receive hook", &hookFailure{cause: cause})
}

func (c *Cache) loadHookIdentity() error {
	if c.config.HookBinary == "" {
		return nil
	}
	c.hookIdentity = &trustedHook{}
	return c.checkHook()
}
