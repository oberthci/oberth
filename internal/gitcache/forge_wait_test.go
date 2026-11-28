package gitcache

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"k8s.io/utils/clock"
)

// A fresh SSH dial and handshake may outlive either former caller bound.
// Exercise the real wait paths with an existing job, without native processes.
func TestForgeReadsShareOneSSHWait(t *testing.T) {
	for _, phase := range []string{"head", "refresh"} {
		for _, delay := range []time.Duration{4 * time.Second, 12 * time.Second, 20 * time.Second, time.Minute} {
			t.Run(phase+"/"+delay.String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { checkForgeWait(t, phase, delay) })
			})
		}
	}
}

func checkForgeWait(t *testing.T, phase string, delay time.Duration) {
	t.Helper()
	now := (clock.RealClock{}).Now
	repo := "origin/team/widget"
	r := Remote{URL: t.TempDir(), RepositoryID: 1, DefaultBranch: "refs/heads/main", repository: repo}
	var logs []string
	c := &Cache{ctx: t.Context(), budgets: defaultGitBudgets(), answers: newHeadAnswers(),
		transfers: &transfers{running: map[string]*transfer{}},
		config: Config{Root: t.TempDir(), Now: now, Upstream: func(context.Context, string) (Remote, error) { return r, nil },
			Log: func(reason, detail string) {
				if reason == reasonForgeWait {
					logs = append(logs, detail)
				}
			},
		},
	}
	p, err := c.path(repo)
	if err != nil {
		t.Fatal(err)
	}
	key := forgeJobKey(p, "admission-head", r, "")
	if phase == "refresh" {
		key = p + "/fetch"
	}
	sha := strings.Repeat("a", 40)
	head := sourcecontract.Ref{Name: r.DefaultBranch, ObjectSHA: sha, CommitSHA: sha}
	old := strings.Repeat("b", 40)
	identity := forgeJobKey(p, "evidence", r, "")
	c.answers.stores[p] = &headState{identity: identity, answer: outcome{
		head:  sourcecontract.Ref{Name: r.DefaultBranch, ObjectSHA: old, CommitSHA: old},
		proof: evidence{store: p, identity: identity, at: now()},
	}}
	job := &transfer{done: make(chan struct{}), unanswered: true}
	c.transfers.running[key] = job
	go func() {
		<-(clock.RealClock{}).After(delay)
		c.transfers.mu.Lock()
		job.result = outcome{head: head}
		delete(c.transfers.running, key)
		c.transfers.mu.Unlock()
		close(job.done)
	}()
	ctx, observation := sourcedelivery.Observe(t.Context(), "receive")
	start := now()
	if phase == "head" {
		got := c.headRead(ctx, p, r, c.budgets.refreshWait)
		err = got.err
		if err == nil && got.head != head {
			t.Fatalf("wrong exact head: %+v", got.head)
		}
	} else {
		_, err = c.refreshQuietly(ctx, repo, true)
	}
	elapsed := now().Sub(start)
	want := min(delay, 30*time.Second)
	checkForgeWaitOutcome(t, delay, elapsed, err)
	c.transfers.mu.Lock()
	left, running := job.left, len(c.transfers.running)
	c.transfers.mu.Unlock()
	if delay > 30*time.Second && (!left || running != 1) {
		t.Error("bounded caller discarded its in-flight job")
	}
	measured := observation.Finish(observationCode(err), err)
	checkForgeWaitObservation(t, measured, logs, want)
	if phase == "head" && job.joiners != 1 {
		t.Errorf("head read did not reuse job: %d", job.joiners)
	}
	t.Logf("phase=%s delay=%s elapsed=%s result=%v", phase, delay, elapsed, err)
	<-job.done
}

func checkForgeWaitOutcome(t *testing.T, delay, elapsed time.Duration, err error) {
	t.Helper()
	if want := min(delay, 30*time.Second); elapsed != want {
		t.Errorf("forge wait clipped: got %s want %s", elapsed, want)
	}
	if delay < 30*time.Second && err != nil {
		t.Errorf("healthy forge refused: %v", err)
	}
	if delay > 30*time.Second && (!forgeSlow(err) || !errors.Is(err, context.DeadlineExceeded)) {
		t.Errorf("dead forge did not fail closed at its bound: %v", err)
	}
}

func checkForgeWaitObservation(t *testing.T, measured sourcedelivery.Summary, logs []string, want time.Duration) {
	t.Helper()
	if measured.Wait[measured.Phase] != want || !measured.Blocked {
		t.Errorf("wait metric: %+v", measured)
	}
	if len(logs) != 1 || logs[0] != measured.Phase.String()+"_wait="+want.String() {
		t.Errorf("forge timing log missing: %v", logs)
	}
}

func TestConcurrentHeadReadsReuseTheirSSHExchange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &Cache{ctx: t.Context(), answers: newHeadAnswers(), transfers: &transfers{running: map[string]*transfer{}}, config: Config{Now: (clock.RealClock{}).Now}}
		r := Remote{RepositoryID: 1, URL: "/forge", DefaultBranch: "refs/heads/main"}
		key := forgeJobKey("/store", "admission-head", r, "")
		job := &transfer{done: make(chan struct{}), unanswered: true}
		c.transfers.running[key] = job
		var callers sync.WaitGroup
		for range 4 {
			callers.Go(func() {
				if result := c.headRead(t.Context(), "/store", r, defaultGitBudgets().refreshWait); result.err != nil {
					t.Error(result.err)
				}
			})
		}
		synctest.Wait()
		if job.joiners != 4 || len(c.transfers.running) != 1 {
			t.Fatalf("reads did not coalesce: %d joins, %d jobs", job.joiners, len(c.transfers.running))
		}
		<-(clock.RealClock{}).After(12 * time.Second)
		c.transfers.mu.Lock()
		delete(c.transfers.running, key)
		c.transfers.mu.Unlock()
		close(job.done)
		callers.Wait()
	})
}

// A full forge wait must leave the gate alive for its decision and bounded
// refusal. Delaying the callback after the wait makes the old equal deadlines
// lose the forge reason deterministically, rather than relying on a race.
func TestAdmissionPreservesForgeReasonAfterFullWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := (clock.RealClock{}).Now
		r := Remote{RepositoryID: 1, URL: "/forge", DefaultBranch: "refs/heads/main", repository: "origin/team/producer"}
		key := forgeJobKey("/store", "admission-head", r, "")
		job := &transfer{done: make(chan struct{})}
		c := &Cache{ctx: t.Context(), budgets: defaultGitBudgets(), answers: newHeadAnswers(),
			transfers: &transfers{running: map[string]*transfer{key: job}},
			config:    Config{AdmissionTimeout: gitport.AdmissionWaitLimit, Now: now},
		}
		exited := make(chan struct{})
		c.config.PreReceive = func(ctx context.Context, _ ReceiveEvent, _ *ReceiveSource) error {
			defer close(exited)
			err := c.headRead(ctx, "/store", r, c.budgets.refreshWait).err
			<-(clock.RealClock{}).After(5 * time.Second)
			return forgeRefusal(reasonForgeSilent, remedyForgeSilent, r.repository, err)
		}
		start := now()
		err := c.checkAdmission(t.Context(), gateSession{}, ReceiveEvent{}, &ReceiveSource{})
		var refusal *publicerr.Error
		if !errors.As(err, &refusal) || refusal.Reason() != reasonForgeSilent {
			t.Errorf("full forge wait lost distinct refusal: %v", err)
		}
		if elapsed := now().Sub(start); elapsed != gitport.ForgeWaitLimit+5*time.Second {
			t.Errorf("admission consumed the refusal reserve: %s", elapsed)
		}
		<-exited
	})
}
