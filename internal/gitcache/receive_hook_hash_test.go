package gitcache_test

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestReceiveHashesHookExactlyOncePerPush(t *testing.T) {
	t.Parallel()
	f, c, next := completionFixture(t)
	var hashes atomic.Int32
	gitcache.ObserveHookHashes(c, func() { hashes.Add(1) })
	old := f.Commit
	for push := range 2 {
		r := completionRequest(t, f, next)
		r.Input = receiveRefInput(t, f, gitcache.RefUpdate{Ref: "refs/heads/topic", OldSHA: old, NewSHA: next})
		r.Deliver = func(context.Context, gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
			return gitcache.ReceiveFeedback{}, nil
		}
		hashes.Store(0)
		if err := c.Receive(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		if got := hashes.Load(); got != 1 {
			t.Fatal("content hashes per push", got)
		}
		if got := f.Git(t, f.Store(), "rev-parse", "refs/heads/topic"); got != next {
			t.Fatal("push did not apply", got)
		}
		if push == 0 {
			old = next
			f.Write(t, "exit.txt", []byte("second push\n"))
			next = f.CommitFile(t, "second push")
		}
	}
}

func TestReceiveRefusesSameSizeHookEditWithRestoredMtime(t *testing.T) {
	t.Parallel()
	f := gittest.New(t)
	cfg := reviewConfig(t, f)
	c := thirdInit(t, cfg)
	info, err := os.Stat(cfg.HookBinary)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(cfg.HookBinary)
	if err != nil {
		t.Fatal(err)
	}
	body[0] ^= 1
	if err = testwait.WriteExecutable(cfg.HookBinary, body, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(cfg.HookBinary, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	var hashes atomic.Int32
	gitcache.ObserveHookHashes(c, func() { hashes.Add(1) })
	err = assertUncheckedRefused(t, c, f)
	var unavailable *gitport.UnavailableError
	if !errors.As(err, &unavailable) || hashes.Load() != 1 {
		t.Fatal("edited hook was not refused by one content hash", err, hashes.Load())
	}
}
