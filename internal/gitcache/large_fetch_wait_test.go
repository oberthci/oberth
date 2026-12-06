package gitcache_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

// Leave only after the caller joins and the native reader observes pack
// progress. A short deadline can expire before either gets scheduled.
func leaveSendingFetch(t *testing.T, c *gitcache.Cache, parent context.Context, call func(context.Context) error) error {
	t.Helper()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- call(ctx) }()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	watchdog := time.NewTimer(5 * time.Second)
	defer watchdog.Stop()
	for !gitcache.FetchWaiterReady(c, gittest.Repository) {
		select {
		case err := <-done:
			return fmt.Errorf("fetch ended before sending: %w", err)
		case <-watchdog.C:
			return fmt.Errorf("fetch did not begin sending")
		case <-tick.C:
		}
	}
	cancel()
	return <-done
}

func leaveRemoteFetch(t *testing.T, c *gitcache.Cache) error {
	t.Helper()
	return leaveSendingFetch(t, c, t.Context(), func(ctx context.Context) error {
		_, err := c.RemoteRef(ctx, gittest.Repository, "refs/heads/main")
		return err
	})
}
