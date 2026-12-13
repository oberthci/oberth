package gitcache_test

import (
	"bytes"
	"context"
	"os"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

// packagedWrapper pauses the fixture's own Git: an older system Git does not
// announce a ref transaction before it locks the refs.
func packagedWrapper(t *testing.T, f *gittest.Fixture) string {
	t.Helper()
	script := reviewWrapper(t, f)
	body, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	system := []byte("os.execv('/usr/bin/git'")
	if bytes.Count(body, system) != 1 {
		t.Fatal("Git wrapper changed")
	}
	if err = writeReviewExecutable(script, bytes.Replace(body, system, []byte("os.execv('"+f.Binary+"'"), 1)); err != nil {
		t.Fatal(err)
	}
	return script
}

// A second push right after the first meets the first one's background
// delivery to the forge. It waits; the delivery still records its ref.
func TestQuickSecondPushPassesAfterTheFirstIsPublished(t *testing.T) {
	f := gittest.New(t)
	f.RequireBatchedReceive(t)
	cfg := reviewConfig(t, f)
	cfg.Binary = packagedWrapper(t, f)
	cfg.PreReceive = func(context.Context, gitcache.ReceiveEvent, *gitcache.ReceiveSource) error { return nil }
	c := thirdInit(t, cfg)
	f.Git(t, f.Store(), "update-ref", "refs/heads/topic", f.Commit)
	f.Write(t, "next.txt", []byte("next\n"))
	next := f.CommitFile(t, "next")
	finish := sync.OnceFunc(pauseReferencePublication(t, c, f))
	defer finish()
	waits := 0
	gitcache.OnPublicationWait(c, func() { waits++; finish() })
	delivered := receiveWithReferenceHook(t, c, f, referencePush{test: referencePreparationCase{name: "quick", input: "change"}, next: next})
	if waits != 1 || delivered != 1 {
		t.Fatal("second push did not wait once and pass", waits, delivered)
	}
	if got := f.Git(t, f.Store(), "rev-parse", "refs/heads/topic"); got != next {
		t.Fatal("second push lost its ref", got)
	}
	if got := f.Git(t, f.Bare, "rev-parse", "refs/heads/topic"); got != f.Commit {
		t.Fatal("first push was not published before the second", got)
	}
}
