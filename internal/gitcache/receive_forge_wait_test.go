//go:build linux

package gitcache_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/testwait"
	"k8s.io/utils/clock"
)

// Delay the forge exchange before any output, as a fresh SSH connection does.
// Every round requires a new producer commit absent from the consumer cache.
// Native delays use an injected budget; forge_wait_test checks the exact
// production 4 s, 12 s and SSH-limit boundaries with a virtual clock.
const receiveForgeWait = 5 * time.Second

func TestReceiveAcceptsSlowHealthySourceForge(t *testing.T) {
	for _, tc := range []struct {
		name        string
		head, fetch time.Duration
	}{
		{"slow exchanges", 400 * time.Millisecond, 400 * time.Millisecond}, {"long exchanges", 1200 * time.Millisecond, 1200 * time.Millisecond}, {"long fetch", 0, 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) { t.Parallel(); checkSlowSourceReceive(t, tc.head, tc.fetch, false) })
	}
}

func TestReceiveRefusesDeadSourceForgeWithinSSHBound(t *testing.T) {
	for range 3 {
		checkSlowSourceReceive(t, 6*time.Second, 0, true)
	}
}

type forgeWaitReceive struct {
	consumer, producer *gittest.Fixture
	cache              *gitcache.Cache
	at                 sourcecontract.Revision
	marker, reads      string
	admissionElapsed   chan time.Duration
}

type forgeWaitReceiveResult struct {
	err         error
	delivered   int
	elapsed     time.Duration
	diagnostics string
}

func newForgeWaitReceive(t *testing.T, headDelay, fetchDelay time.Duration, dead bool) *forgeWaitReceive {
	t.Helper()
	x := &forgeWaitReceive{consumer: gittest.New(t), producer: gittest.New(t), admissionElapsed: make(chan time.Duration, 1)}
	cfg := reviewConfig(t, x.consumer)
	cfg.Upstream = func(_ context.Context, repo string) (gitcache.Remote, error) {
		bare := x.consumer.Bare
		if repo == pinnedPipeline {
			bare = x.producer.Bare
		}
		return gitcache.Remote{RepositoryID: 1, URL: bare, DefaultBranch: "refs/heads/main"}, nil
	}
	x.marker, x.reads = filepath.Join(x.consumer.Root, "armed"), filepath.Join(x.consumer.Root, "forge-reads")
	cfg.Binary = x.wrapper(t, headDelay, fetchDelay, dead)
	cfg.PreReceive = func(ctx context.Context, _ gitcache.ReceiveEvent, s *gitcache.ReceiveSource) error {
		started := (clock.RealClock{}).Now()
		id, reachable, err := s.Pin(ctx, x.at)
		x.admissionElapsed <- (clock.RealClock{}).Since(started)
		if err != nil {
			return err
		}
		if id != 1 || !reachable {
			return errors.New("exact producer commit is not reachable")
		}
		return nil
	}
	x.cache = reviewNew(t, cfg)
	gitcache.SetHeadWait(x.cache, 200*time.Millisecond)
	wait := receiveForgeWait
	if !dead {
		// Healthy receives also run local object and ancestry commands.
		wait = 30 * time.Second
	}
	gitcache.SetRefreshWait(x.cache, wait)
	gitcache.SetAdmissionTimeout(x.cache, wait+gitport.AdmissionReserve)
	for _, repo := range []string{gittest.Repository, pinnedPipeline} {
		if err := x.cache.Init(t.Context(), repo); err != nil {
			t.Fatal(err)
		}
	}
	x.consumer.Git(t, x.consumer.Store(), "fetch", x.consumer.Bare, "+refs/heads/*:refs/heads/*")
	return x
}

func (x *forgeWaitReceive) wrapper(t *testing.T, headDelay, fetchDelay time.Duration, dead bool) string {
	t.Helper()
	path := filepath.Join(x.consumer.Root, "git")
	body := fmt.Sprintf(`#!/bin/sh
forge= op=
for arg do
 [ "$arg" = '%s' ] && forge=1
 case "$arg" in ls-remote|fetch) op=$arg;; esac
done
if [ -n "$forge" ] && [ -f '%s' ]; then
 echo "$op" >> '%s'
 case "$op" in ls-remote) sleep %.3f;; fetch) sleep %.3f;; esac
 if [ '%t' = true ]; then echo '%s' >&2; exit 128; fi
fi
exec '%s' "$@"
`, x.producer.Bare, x.marker, x.reads, headDelay.Seconds(), fetchDelay.Seconds(), dead, gitssh.ReasonUnanswered, x.consumer.Binary)
	if err := testwait.WriteExecutable(path, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func (x *forgeWaitReceive) advance(t *testing.T, round int) string {
	t.Helper()
	x.producer.Write(t, "producer.txt", fmt.Appendf(nil, "producer %d\n", round))
	commit := x.producer.CommitFile(t, "advance producer")
	x.producer.Git(t, x.producer.Work, "push", "-q", x.producer.Bare, "HEAD:refs/heads/main")
	x.at = sourcecontract.Revision{Repository: pinnedPipeline, Commit: commit}
	if err := os.WriteFile(x.marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	x.consumer.Write(t, "consumer.txt", fmt.Appendf(nil, "consumer %d\n", round))
	return x.consumer.CommitFile(t, "advance consumer")
}

func (x *forgeWaitReceive) receive(t *testing.T, old, next string) forgeWaitReceiveResult {
	t.Helper()
	var diagnostics bytes.Buffer
	result := forgeWaitReceiveResult{}
	result.err = x.cache.Receive(t.Context(), gitcache.ReceiveRequest{
		Repository: gittest.Repository, Actor: "operator", Fingerprint: "key", AlwaysRun: true, AllowDefault: true,
		Admission: gitcache.ReleaseAdmission{DefaultBranch: "refs/heads/main", SHA: x.consumer.Commit},
		Input:     receiveInput(t, x.consumer, old, next), Output: &diagnostics,
		Deliver: func(context.Context, gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
			result.delivered++
			return gitcache.ReceiveFeedback{}, nil
		},
	})
	select {
	case result.elapsed = <-x.admissionElapsed:
	default:
		t.Fatal("receive did not complete its producer proof", result.err)
	}
	result.diagnostics = diagnostics.String()
	return result
}

func checkSlowSourceReceive(t *testing.T, headDelay, fetchDelay time.Duration, dead bool) {
	t.Helper()
	x := newForgeWaitReceive(t, headDelay, fetchDelay, dead)
	// A saved earlier answer cannot decide a new commit absent from the cache.
	if dead {
		at := sourcecontract.Revision{Repository: pinnedPipeline, Commit: x.producer.Commit}
		restore := gitcache.SetHeadWait(x.cache, 30*time.Second)
		gitcache.SetRefreshWait(x.cache, 30*time.Second)
		_, reachable, err := x.cache.Pin(t.Context(), at)
		gitcache.SetRefreshWait(x.cache, receiveForgeWait)
		restore()
		if err != nil || !reachable {
			t.Fatal("could not establish prior head answer", reachable, err)
		}
	}
	old, rounds := x.consumer.Commit, 2
	if dead {
		rounds = 1
	}
	for round := range rounds {
		next := x.advance(t, round)
		result := x.receive(t, old, next)
		checkForgeWaitReceiveResult(t, result, dead)
		if !dead {
			old = next
		}
		if got := x.consumer.Git(t, x.consumer.Store(), "rev-parse", "refs/heads/main"); got != old {
			t.Fatalf("wrong exact ref: got %s want %s", got, old)
		}
		t.Logf("push %d/%d: head=%s fetch=%s dead=%t elapsed=%s", round+1, rounds, headDelay, fetchDelay, dead, result.elapsed)
	}
	x.checkReads(t, rounds, dead)
}

func checkForgeWaitReceiveResult(t *testing.T, result forgeWaitReceiveResult, dead bool) {
	t.Helper()
	if !dead {
		if result.err != nil || result.delivered != 1 {
			t.Fatalf("healthy source push refused after %s: deliveries=%d err=%v\n%s", result.elapsed, result.delivered, result.err, result.diagnostics)
		}
		return
	}
	var refusal *publicerr.Error
	if !errors.As(result.err, &refusal) || refusal.Reason() != gitcache.ReasonForgeSilent {
		t.Fatalf("dead forge lost distinct refusal: %v\n%s", result.err, result.diagnostics)
	}
	if publicerr.CheckMessage(refusal.Reason(), 40) != nil || publicerr.CheckMessage(refusal.Remedy(), 120) != nil {
		t.Fatal("forge refusal exceeds message bounds", result.err)
	}
	if result.delivered != 0 || result.elapsed < receiveForgeWait || result.elapsed > receiveForgeWait+gitport.AdmissionReserve {
		t.Fatalf("dead forge delivered or missed the forge/reporting bounds: %+v", result)
	}
}

func (x *forgeWaitReceive) checkReads(t *testing.T, rounds int, dead bool) {
	t.Helper()
	raw, err := os.ReadFile(x.reads)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(raw), "ls-remote\n"); got != rounds {
		t.Fatalf("head exchanges retried: %d want %d", got, rounds)
	}
	if !dead {
		if got := strings.Count(string(raw), "fetch\n"); got != rounds {
			t.Fatalf("fetches retried: %d want %d", got, rounds)
		}
	}
}
