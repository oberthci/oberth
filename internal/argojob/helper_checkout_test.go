package argojob

import (
	"os"
	"path/filepath"
	"testing"
)

// Tool caches such as a Go module cache keep read-only directories.
func TestLiveCommitReplacesReadOnlyDirectories(t *testing.T) {
	root, sha, wire := liveCheckoutFixture(t)
	dir := filepath.Join(root, "cache", "module")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	writeIndexFile(t, filepath.Join(dir, "file"), []byte("cached\n"))
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	r := liveCheckoutRuntime(t, root)
	o, _ := startTestHoldOwner(t, r)
	resumeLiveCheckout(t, r, sha, wire)
	if o.closed || len(o.dispatch) != 1 {
		t.Fatal("a read-only directory ended the hold")
	}
	if _, err := os.Lstat(filepath.Join(root, "cache")); !os.IsNotExist(err) {
		t.Fatal("the previous checkout survived", err)
	}
}
