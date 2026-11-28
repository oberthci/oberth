package gitcache

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/sourcecontract"
	"k8s.io/utils/clock"
)

func TestReviewDefaultProofRegistrationHasIndependentBound(t *testing.T) {
	for _, entry := range []string{"default", "received"} {
		for _, inherited := range []time.Duration{0, 100 * time.Millisecond} {
			for _, limit := range []time.Duration{2 * time.Second, defaultGitBudgets().refreshWait} {
				t.Run(entry+"/"+inherited.String()+"/"+limit.String(), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) { checkProofRegistration(t, entry, inherited, limit) })
				})
			}
		}
	}
}

func checkProofRegistration(t *testing.T, entry string, inherited, limit time.Duration) {
	t.Helper()
	ctx := t.Context()
	if inherited > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, inherited)
		defer cancel()
	}
	now := (clock.RealClock{}).Now
	stop := errors.New("registration inspection complete")
	c := &Cache{answers: newHeadAnswers(), budgets: defaultGitBudgets(), config: Config{Now: now, Upstream: func(got context.Context, _ string) (Remote, error) {
		deadline, ok := got.Deadline()
		if !ok || deadline.Sub(now()) != limit {
			t.Errorf("proof registration did not receive independent bounded wait: inherited=%v hasDeadline=%v remaining=%v", inherited, ok, deadline.Sub(now()))
		}
		<-time.After(time.Second)
		if got.Err() != nil {
			t.Error("admission expiry canceled proof registration", context.Cause(got))
		}
		return Remote{}, stop
	}}}
	c.budgets.refreshWait = limit
	at := sourcecontract.Revision{Repository: "origin/team/widget", Commit: strings.Repeat("a", 40)}
	read := c.DefaultAncestor
	if entry == "received" {
		read = func(ctx context.Context, at sourcecontract.Revision) (sourcecontract.Ref, bool, error) {
			return c.ReceivedDefaultAncestor(ctx, at, "received-proof")
		}
	}
	head, allowed, err := read(ctx, at)
	if allowed || head.Name != "" || !errors.Is(err, stop) {
		t.Fatalf("inspection did not stop closed: %+v %v %v", head, allowed, err)
	}
}

func TestReviewDefaultProofOneBoundAndFailClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := (clock.RealClock{}).Now
		repo := "origin/team/widget"
		remote := Remote{RepositoryID: 1, URL: t.TempDir(), DefaultBranch: "refs/heads/main"}
		c := &Cache{
			ctx: t.Context(), budgets: defaultGitBudgets(),
			config: Config{Root: t.TempDir(), Now: now, Upstream: func(context.Context, string) (Remote, error) {
				<-time.After(5 * time.Second)
				return remote, nil
			}},
			answers: newHeadAnswers(), transfers: &transfers{running: map[string]*transfer{}},
		}
		p, err := c.path(repo)
		if err != nil {
			t.Fatal(err)
		}
		remote.repository = repo
		key := forgeJobKey(p, "admission-head", remote, "")
		job := &transfer{done: make(chan struct{})}
		c.transfers.running[key] = job
		sha := strings.Repeat("a", 40)
		identity := forgeJobKey(p, "evidence", remote, "")
		c.answers.stores[p] = &headState{identity: identity, answer: outcome{
			head:  sourcecontract.Ref{Name: remote.DefaultBranch, ObjectSHA: sha, CommitSHA: sha},
			proof: evidence{store: p, identity: identity, at: now().Add(-time.Second)},
		}}
		caller, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		start := now()
		head, allowed, err := c.DefaultAncestor(caller, sourcecontract.Revision{Repository: repo, Commit: sha})
		if elapsed := now().Sub(start); elapsed != 30*time.Second {
			t.Errorf("proof wait did not use one 30s budget including registration: %v", elapsed)
		}
		if err == nil || allowed || head.Name != "" {
			t.Fatalf("stalled read used old answer: %+v %v %v", head, allowed, err)
		}
		if len(c.transfers.running) != 1 || job.joiners != 1 || !job.left {
			t.Fatalf("proof retried or did not leave its one job: jobs=%d joiners=%d left=%v", len(c.transfers.running), job.joiners, job.left)
		}
	})
}
