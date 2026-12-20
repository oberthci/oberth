package gitcache

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"k8s.io/utils/clock"
)

func TestPolicyProofSupersessionSharesOneWait(t *testing.T) {
	for _, callerBound := range []time.Duration{3 * time.Second, time.Minute} {
		t.Run(callerBound.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkPolicySupersessionWait(t, callerBound)
			})
		})
	}
}

func checkPolicySupersessionWait(t *testing.T, callerBound time.Duration) {
	t.Helper()
	now := (clock.RealClock{}).Now
	repo := "origin/team/widget"
	r := Remote{repository: repo, RepositoryID: 1, URL: t.TempDir(), DefaultBranch: "refs/heads/main"}
	c := &Cache{ctx: t.Context(), budgets: defaultGitBudgets(), answers: newHeadAnswers(),
		config: Config{Root: t.TempDir(), Now: now}, transfers: &transfers{running: map[string]*transfer{}},
	}
	c.budgets.refreshWait = 5 * time.Second
	p, err := c.path(repo)
	if err != nil {
		t.Fatal(err)
	}
	key := forgeJobKey(p, "head", r, "")
	sha := strings.Repeat("a", 40)
	head := gitport.Ref{Name: r.DefaultBranch, ObjectSHA: sha, CommitSHA: sha}
	state := &headState{identity: proofIdentity(r)}
	c.answers.stores[p] = state
	reads := 0
	publishDuringRead := func() {
		done := make(chan struct{})
		close(done)
		proof := state.token(p)
		proof.at = now()
		reads++
		state.invalidate()
		c.transfers.running[key] = &transfer{done: done, result: outcome{head: head, proof: proof}}
	}
	publishDuringRead()
	ctx, cancel := context.WithTimeout(t.Context(), callerBound)
	defer cancel()
	start := now()
	bound := min(callerBound, c.budgets.refreshWait)
	c.config.Upstream = func(wait context.Context, _ string) (Remote, error) {
		deadline, ok := wait.Deadline()
		if !ok || !deadline.Equal(start.Add(bound)) {
			t.Errorf("registration recheck has deadline %v, want %v", deadline, start.Add(bound))
			return Remote{}, errors.New("wrong wait bound")
		}
		if deadline.Sub(now()) <= time.Second {
			<-wait.Done()
			return Remote{}, context.Cause(wait)
		}
		<-time.After(time.Second)
		publishDuringRead()
		return r, nil
	}
	result := c.policyProof(ctx, p, r)
	var unavailable *gitport.UnavailableError
	if result.head != (gitport.Ref{}) || !errors.As(result.err, &unavailable) ||
		unavailable.Op != "refresh" || !errors.Is(result.err, context.DeadlineExceeded) {
		t.Fatal("exhausted wait did not fail closed as a refresh outage", result)
	}
	if elapsed := now().Sub(start); elapsed != bound || reads != int(bound/time.Second) {
		t.Fatalf("spent %v on %d observations, want %v on %d", elapsed, reads, bound, bound/time.Second)
	}
}

func TestPolicyProofDiscardsSupersededEmptyForge(t *testing.T) {
	now := (clock.RealClock{}).Now
	r := Remote{repository: "origin/team/widget", RepositoryID: 1, URL: t.TempDir(), DefaultBranch: "refs/heads/main"}
	c := &Cache{ctx: t.Context(), budgets: defaultGitBudgets(), answers: newHeadAnswers(),
		config: Config{Root: t.TempDir(), Now: now}, transfers: &transfers{running: map[string]*transfer{}},
	}
	p, err := c.path(r.repository)
	if err != nil {
		t.Fatal(err)
	}
	key := forgeJobKey(p, "head", r, "")
	state := &headState{identity: proofIdentity(r)}
	c.answers.stores[p] = state
	proof := state.token(p)
	proof.at = now()
	state.invalidate()
	done := make(chan struct{})
	close(done)
	c.transfers.running[key] = &transfer{done: done, result: outcome{proof: proof, err: &gitport.EmptyRepositoryError{}}}
	outage := unavailable("forge", errors.New("forge read failed"))
	c.config.Upstream = func(context.Context, string) (Remote, error) {
		c.transfers.running[key] = &transfer{done: done, result: outcome{err: outage}}
		return r, nil
	}
	if result := c.policyProof(t.Context(), p, r); !errors.Is(result.err, outage) || result.head != (gitport.Ref{}) {
		t.Fatal("a superseded empty forge could authorize bootstrap", result)
	}
}
