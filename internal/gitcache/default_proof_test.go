//go:build linux

package gitcache_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestDefaultProofReusesAdmissionHeadJob(t *testing.T) {
	for _, state := range []string{"in flight", "answered during proof"} {
		t.Run(state, func(t *testing.T) { checkDefaultProofHeadJob(t, state) })
	}
}

func checkDefaultProofHeadJob(t *testing.T, state string) {
	t.Helper()
	f := gittest.New(t)
	cfg := reviewConfig(t, f)
	upstream := cfg.Upstream
	entered, proceed := make(chan struct{}), make(chan struct{})
	var pause atomic.Bool
	cfg.Upstream = func(ctx context.Context, repo string) (gitcache.Remote, error) {
		if pause.Swap(false) {
			close(entered)
			<-proceed
		}
		return upstream(ctx, repo)
	}
	forge := holdForges(t, &cfg, f.Binary, map[string]string{"origin": f.Bare})
	c := reviewNew(t, cfg)
	t.Cleanup(forge.release)
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	forge.arm(t)
	forge.holdOnly(t, "ls-remote")
	gitcache.SetHeadWait(c, 100*time.Millisecond)
	at := sourcecontract.Revision{Repository: gittest.Repository, Commit: f.Commit}
	assertPin(t, c, at, pinWant{1, true})
	pause.Store(true)
	result := make(chan error, 1)
	go func() {
		head, reachable, err := c.DefaultAncestor(t.Context(), at)
		if err == nil && (!reachable || head.CommitSHA != f.Commit) {
			err = fmt.Errorf("head %+v reachable %v", head, reachable)
		}
		result <- err
	}()
	<-entered
	if state == "answered during proof" {
		forge.release()
		gitcache.WaitBackground(c)
	}
	close(proceed)
	if state == "in flight" {
		if err := waitHeadCaller(c, gittest.Repository, result); err != nil {
			t.Fatal(err)
		}
		forge.release()
	}
	if err := <-result; err != nil {
		t.Fatal("live admission head did not prove the default branch", err)
	}
	if got := forge.asked(t, "origin"); got != 1 {
		t.Fatal("proof started a second head exchange", got)
	}
}

func waitHeadCaller(c *gitcache.Cache, repo string, result <-chan error) error {
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	watchdog := time.NewTimer(30 * time.Second)
	defer watchdog.Stop()
	for gitcache.HeadWaiters(c, repo) != 1 {
		select {
		case err := <-result:
			return errors.Join(errors.New("caller ended before joining the held head read"), err)
		case <-tick.C:
		case <-watchdog.C:
			return fmt.Errorf("caller did not join the held head read")
		}
	}
	return nil
}
