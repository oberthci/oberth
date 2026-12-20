package gitcache_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

// A power loss during a fetch can leave its pin empty. Git then refuses to
// collect the repository until a restart removes the pin; run pins stay.
func TestRestartRemovesUploadPins(t *testing.T) {
	t.Parallel()
	f := gittest.New(t)
	cfg := reviewConfig(t, f)
	c := thirdInit(t, cfg)
	run := "refs/oberth/keep/run-1/" + f.Commit
	f.Git(t, f.Store(), "update-ref", run, f.Commit)
	pin := filepath.Join(f.Store(), "refs", "oberth", "keep", "upload-1", f.Commit)
	if err := os.MkdirAll(filepath.Dir(pin), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pin, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.GC(t.Context()); err == nil {
		t.Fatal("Git collected a repository with an empty ref; the cleanup is no longer needed")
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	f.Git(t, f.Store(), "update-ref", run, f.Commit)
	c = reviewNew(t, cfg)
	if _, err := os.Stat(filepath.Dir(pin)); !os.IsNotExist(err) {
		t.Fatal("restart kept an upload pin", err)
	}
	f.Git(t, f.Store(), "rev-parse", "--verify", run)
	if err := c.GC(t.Context()); err != nil {
		t.Fatal("collection after a restart:", err)
	}
}
