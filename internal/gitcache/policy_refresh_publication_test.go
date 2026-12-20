package gitcache_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/contracttest"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

// agedCache is a cache due for a refresh that counts the refreshes of a live
// read and the failures logged for its caller.
type agedCache struct {
	c                 *gitcache.Cache
	f                 *gittest.Fixture
	topic             string
	refreshes, logged atomic.Int32
}

// A live default read of an aged cache refreshes it first. A change that
// supersedes that refresh is read again like one that supersedes the head.
func TestLiveDefaultDuringSupersededRefresh(t *testing.T) {
	contracttest.NativeProcess(t)
	reads := map[string]func(context.Context, *gitcache.Cache) error{
		"policy file": func(ctx context.Context, c *gitcache.Cache) error {
			_, _, err := c.DefaultFile(ctx, gittest.Repository, "file.txt")
			return err
		},
		"checkout": func(ctx context.Context, c *gitcache.Cache) error {
			_, err := c.Checkout(ctx, gittest.Repository, sourcecontract.Ref{})
			return err
		},
	}
	checks := map[string]func(*testing.T, func(context.Context, *gitcache.Cache) error){
		"topic publication":    checkRefreshDuringPublication,
		"registration receipt": checkRefreshDuringRegistration,
		"every refresh":        checkRefreshAlwaysSuperseded,
	}
	for name, read := range reads {
		for change, check := range checks {
			t.Run(name+"/"+change, func(t *testing.T) { check(t, read) })
		}
	}
}

func checkRefreshDuringPublication(t *testing.T, read func(context.Context, *gitcache.Cache) error) {
	x := newAgedCache(t)
	intent := publicationFor(x.f, "refs/heads/topic", x.topic, "")
	intent.ReceivedHeads = []string{""}
	x.supersede(t, 1, func(ctx context.Context) error { _, err := x.c.Publish(ctx, intent); return err })
	if err := read(x.owned(t), x.c); err != nil || x.refreshes.Load() != 2 || x.logged.Load() != 0 {
		t.Fatal("a topic publication ended the live read", err, x.refreshes.Load(), x.logged.Load())
	}
}

func checkRefreshDuringRegistration(t *testing.T, read func(context.Context, *gitcache.Cache) error) {
	x := newAgedCache(t)
	x.supersede(t, 1, func(ctx context.Context) error {
		return x.c.RegistrationChange(ctx, gittest.Repository, func() error { return nil })
	})
	var outage *gitport.UnavailableError
	if err := read(x.owned(t), x.c); !errors.As(err, &outage) || outage.Op != "refresh" || x.refreshes.Load() != 1 {
		t.Fatal("a registration change during the refresh was not refused", err, x.refreshes.Load())
	}
}

func checkRefreshAlwaysSuperseded(t *testing.T, read func(context.Context, *gitcache.Cache) error) {
	x := newAgedCache(t)
	gitcache.SetRefreshWait(x.c, 500*time.Millisecond)
	x.supersede(t, 1<<30, func(context.Context) error { gitcache.SupersedeEvidence(x.c, gittest.Repository); return nil })
	if err := read(x.owned(t), x.c); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("the refresh wait did not bound the repeated refresh", err)
	}
}

func newAgedCache(t *testing.T) *agedCache {
	t.Helper()
	x := &agedCache{f: gittest.New(t)}
	cfg := reviewConfig(t, x.f)
	var age atomic.Int64
	cfg.Now = func() time.Time { return time.Unix(2000000000, age.Load()) }
	x.c = reviewNew(t, cfg)
	if err := x.c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	x.f.Write(t, "topic", []byte("topic"))
	x.topic = x.f.CommitFile(t, "topic")
	x.f.Git(t, x.f.Store(), "fetch", x.f.Work, x.topic+":refs/heads/topic")
	age.Store(int64(gitcache.RefreshInterval))
	return x
}

// supersede runs change inside each of the first limit refreshes, after the
// forge answered and before its snapshot is imported.
func (x *agedCache) supersede(t *testing.T, limit int32, change func(context.Context) error) {
	t.Helper()
	ctx := t.Context()
	gitcache.EvidenceBarrier(x.c, func(phase string) {
		if phase != "snapshot" || x.refreshes.Add(1) > limit {
			return
		}
		if err := change(ctx); err != nil {
			t.Error("the refresh was not superseded", err)
		}
	})
}

func (x *agedCache) owned(t *testing.T) context.Context {
	t.Helper()
	return gitport.WithPromotionFailure(t.Context(), gitport.PromotionFailure{Report: func(*gitport.UnavailableError) { x.logged.Add(1) }})
}
