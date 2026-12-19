package gitcache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
)

// A shared transfer runs with its starter's promotion owner and writes any
// failure it ends with under that owner, once, before a joined caller reads
// it: also a failure no native command logged.
func TestSharedTransferLogsItsFailureUnderTheStarter(t *testing.T) {
	c := &Cache{ctx: t.Context(), budgets: defaultGitBudgets(), transfers: &transfers{running: map[string]*transfer{}}}
	var mu sync.Mutex
	var lines []string
	starter := &gitport.PromotionFailure{Repository: "origin/team/widget", Stage: "starter"}
	starter.Report = func(err *gitport.UnavailableError) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, starter.Diagnostic(err).Error())
	}
	failure := &gitport.UnavailableError{Op: "refresh", Cause: errors.New("fixture local failure")}
	release := make(chan struct{})
	var carried *gitport.PromotionFailure
	job := c.joinTransfer("fixture", starter, func(ctx context.Context, _ *atomic.Bool) outcome {
		carried = gitport.PromotionFailureFrom(ctx)
		<-release
		return outcome{err: failure}
	}, noEnd)
	joiner := &gitport.PromotionFailure{Stage: "joiner", Report: func(*gitport.UnavailableError) { t.Error("joined caller's owner logged") }}
	if c.joinTransfer("fixture", joiner, func(context.Context, *atomic.Bool) outcome {
		t.Error("joined caller started its own transfer")
		return outcome{}
	}, noEnd) != job {
		t.Fatal("second caller did not join")
	}
	close(release)
	result, ended := c.awaitTransfer(t.Context(), "fixture", job)
	if !ended || !errors.Is(result.err, failure) || carried == nil || carried.Stage != "starter" {
		t.Fatal("transfer lost its failure or its starter's owner", result.err, carried)
	}
	joiner.Log(failure)
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 1 {
		t.Fatalf("shared failure lines %q; want one under the starter", lines)
	}
}
