package gitcache

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/utils/clock"
)

// Keep the logical deadline guards executable even on hosts that cannot
// run the native rewritten-head fixtures. Only the held head exchange is
// supplied here; headRead and CheckDefaultPush own their actual waits.
func TestHeadReadCallerDeadlineDoesNotMarkUnanswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, p, r, job, release, answered := heldHeadExchange(t)
		defer release()
		caller, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		first := make(chan outcome, 1)
		go func() { first <- c.headRead(caller, p, r, c.budgets.headWait) }()
		synctest.Wait()
		cancel(context.DeadlineExceeded)
		<-first
		if c.unansweredRead(job) {
			t.Error("the caller's own deadline marked the forge read unanswered")
		}
		second := make(chan outcome, 1)
		go func() { second <- c.headRead(t.Context(), p, r, c.budgets.headWait) }()
		synctest.Wait()
		select {
		case got := <-second:
			t.Fatal("the next caller decided before the held head answered", got.err)
		default:
		}
		release()
		if got := <-second; !errors.Is(got.err, answered) {
			t.Fatal("the next caller lost the head exchange's answer", got.err)
		}
		c.transfers.wait.Wait()
	})
}

func TestDefaultPushWaitExceedsCachedHeadWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, _, r, _, release, answered := heldHeadExchange(t)
		defer release()
		c.budgets.headWait = time.Nanosecond
		s := &ReceiveSource{base: c, pushed: c, ctx: t.Context(), event: ReceiveEvent{Repository: r.repository}}
		checked := make(chan error, 1)
		go func() { checked <- s.CheckDefaultPush(t.Context(), RefUpdate{Ref: r.DefaultBranch}) }()
		synctest.Wait()
		(clock.RealClock{}).Sleep(time.Millisecond)
		synctest.Wait()
		select {
		case err := <-checked:
			t.Fatal("default push stopped at the cached head wait before the live answer", err)
		default:
		}
		release()
		if err := <-checked; !errors.Is(err, answered) {
			t.Fatal("default push lost its independent head answer", err)
		}
		c.transfers.wait.Wait()
	})
}

func heldHeadExchange(t *testing.T) (*Cache, string, Remote, *transfer, func(), error) {
	t.Helper()
	r := Remote{repository: "origin/team/widget", RepositoryID: 1, URL: t.TempDir(), DefaultBranch: "refs/heads/main"}
	c := &Cache{
		ctx: t.Context(), budgets: defaultGitBudgets(), answers: newHeadAnswers(),
		transfers: &transfers{running: map[string]*transfer{}},
		gates:     &repositoryGates{repos: map[string]chan struct{}{}},
		activeMu:  &sync.Mutex{}, active: map[string]bool{},
		config: Config{Root: t.TempDir(), Now: (clock.RealClock{}).Now,
			Upstream: func(context.Context, string) (Remote, error) { return r, nil }},
	}
	p, err := c.path(r.repository)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	answered := errors.New("held head answered")
	job := c.joinTransfer(forgeJobKey(p, "admission-head", r, ""), nil, func(context.Context, *atomic.Bool) outcome {
		<-released
		return outcome{err: answered}
	}, noEnd)
	return c, p, r, job, release, answered
}
