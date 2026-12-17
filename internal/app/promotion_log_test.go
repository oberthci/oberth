//go:build linux

package app_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/service"
)

type promotionLogSource struct {
	service.Source
	cache interface {
		DefaultFile(context.Context, string, string) (gitport.Ref, gitport.File, error)
	}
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
	cache := native.CacheWithDiagnostics(t,
		func(reason, detail string) {
			if reason == gitport.ForgeStatusReason {
				logs <- "cache: " + reason + ": " + detail
			}
		}, func() time.Time { return time.Unix(2000000000, age.Load()) })
	for len(logs) > 0 {
		<-logs
	}
	landedOK(t, os.Rename(native.Bare, native.Bare+".offline"))
	operation := "ls-remote"
	if expired {
		// Advance only the fake cache clock to an expired snapshot.
		age.Store(int64(time.Hour))
		operation = "fetch"
	}
	c := newServicePorts(t, f.runs.Store, f.new(t))
	c.OnError = func(err error) { logs <- "service: " + fmt.Sprint(err) }
	c.Source = promotionLogSource{Source: c.Source, cache: cache}
	s, err := service.New(t.Context(), c)
	landedOK(t, err)
	t.Cleanup(func() { landedOK(t, s.Shutdown(context.Background())) })
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "developer", AuthMethod: "key", Admin: true}}
	args := apicontract.PromoteArgs{Repo: repo, SHA: sha}
	_, err = s.PreparePromote(t.Context(), caller, args)
	if err == nil {
		t.Fatal("offline forge allowed promotion")
	}
	if count := len(logs); count != 1 {
		t.Fatalf("one promote attempt emitted %d failure logs; want 1", count)
	}
	checkForgePromotionLogContext(t, <-logs, args, operation)
}

func checkForgePromotionLogContext(t *testing.T, line string, args apicontract.PromoteArgs, operation string) {
	t.Helper()
	for _, fact := range []string{args.Repo, args.SHA, `operation="` + operation + `"`, "side=forge", "before record", "exit_status=128"} {
		if !strings.Contains(line, fact) {
			t.Fatal("forge failure lost promotion context or native cause facts")
		}
	}
}
