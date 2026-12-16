package gitcache_test

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

// A completed read returns its result. Leave a held fetch only after the
// caller joins and the native reader observes pack progress; a short deadline
// can expire before either gets scheduled.
func leaveSendingFetch(t *testing.T, c *gitcache.Cache, parent context.Context, call func(context.Context) error) error {
	t.Helper()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- call(ctx) }()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for !gitcache.FetchWaiterReady(c, gittest.Repository) {
		select {
		case err := <-done:
			return err
		case <-t.Context().Done():
			return t.Context().Err()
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
