//go:build linux

package app_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/service"
)

type promotionLogSource struct {
	service.Source
	cache *gitcache.Cache
}

func (s promotionLogSource) DefaultFile(ctx context.Context, repo, path string) (gitport.Ref, gitport.File, error) {
	return s.cache.DefaultFile(ctx, repo, path)
}

func TestReviewForgeFailureLogsOnce(t *testing.T) {
	checkForgePromotionFailureLogsOnce(t, false)
}

func TestPromotionRefreshFailureLogsOnce(t *testing.T) {
	checkForgePromotionFailureLogsOnce(t, true)
}

func checkForgePromotionFailureLogsOnce(t *testing.T, expired bool) {
	t.Helper()
	f := newFixture(t)
	native := gittest.New(t)
	repo, sha := request().Repository, strings.Repeat("a", 40)
	logs := make(chan string, 20)
	var age atomic.Int64
	cache, err := gitcache.New(t.Context(), gitcache.Config{
		Root: filepath.Join(native.Root, "cache"), Scratch: filepath.Join(native.Root, "scratch"), Binary: native.Binary,
		Now: func() time.Time { return time.Unix(2000000000, age.Load()) },
		Upstream: func(context.Context, string) (gitcache.Remote, error) {
			return gitcache.Remote{RepositoryID: 1, URL: native.Bare, DefaultBranch: "refs/heads/main"}, nil
		},
		Log: func(reason, detail string) {
			if reason == gitport.ForgeStatusReason {
				logs <- "cache: " + reason + ": " + detail
			}
		},
	})
	landedOK(t, err)
	t.Cleanup(func() { _ = cache.Close() })
	landedOK(t, cache.Init(t.Context(), repo))
	for len(logs) > 0 {
		<-logs
	}
	landedOK(t, os.Rename(native.Bare, native.Bare+".offline"))
	if expired {
		age.Store(int64(gitcache.RefreshInterval))
	}
	c := newServicePorts(t, f.runs.Store, f.new(t))
	c.OnError = func(err error) { logs <- "service: " + fmt.Sprint(err) }
	c.Source = promotionLogSource{Source: c.Source, cache: cache}
	s, err := service.New(t.Context(), c)
	landedOK(t, err)
	t.Cleanup(func() { landedOK(t, s.Shutdown(context.Background())) })
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "developer", AuthMethod: "key", Admin: true}}
	_, err = s.PreparePromote(t.Context(), caller, apicontract.PromoteArgs{Repo: repo, SHA: sha})
	if err == nil {
		t.Fatal("offline forge allowed promotion")
	}
	if count := len(logs); count != 1 {
		t.Fatalf("one promote attempt emitted %d failure logs; want 1", count)
	}
	checkForgePromotionLogContext(t, <-logs, repo, sha)
}

func checkForgePromotionLogContext(t *testing.T, line, repo, sha string) {
	t.Helper()
	for _, fact := range []string{repo, sha, "operation=", "side=forge", "before record", "exit_status=128"} {
		if !strings.Contains(line, fact) {
			t.Fatal("forge failure lost promotion context or native cause facts")
		}
	}
}
