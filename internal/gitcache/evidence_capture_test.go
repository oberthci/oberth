package gitcache

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestEvidenceCaptureUsesLookupReceipt(t *testing.T) {
	remote := Remote{URL: "ssh://git@forge.oberth.ci/team/producer.git", RepositoryID: 1, DefaultBranch: "refs/heads/main"}
	calls := 0
	c := &Cache{ctx: t.Context(), answers: newHeadAnswers(), activeMu: &sync.Mutex{},
		gates: &repositoryGates{repos: make(map[string]chan struct{})},
		config: Config{Root: t.TempDir(), Now: func() time.Time { return time.Unix(2000000000, 0) }, Upstream: func(context.Context, string) (Remote, error) {
			calls++
			return remote, nil
		}}}
	r, err := c.lookupRegistration(t.Context(), "origin/team/producer")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(c.config.Root, "producer.git")
	c.answers.stores[p] = &headState{identity: proofIdentity(r)}
	if _, err := c.beginEvidence(t.Context(), p, r); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("evidence capture repeated registration resolution", calls)
	}
	c.registrationBoundary("origin", true)
	if _, err := c.beginEvidence(t.Context(), p, r); err == nil {
		t.Fatal("evidence capture crossed an active registration receipt")
	}
	c.registrationBoundary("origin", false)
	if _, err := c.beginEvidence(t.Context(), p, r); err == nil {
		t.Fatal("evidence capture crossed a completed registration receipt")
	}
	r, err = c.lookupRegistration(t.Context(), r.repository)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.beginEvidence(t.Context(), p, r); err != nil {
		t.Fatal("current registration receipt refused", err)
	}
	if calls != 2 {
		t.Fatal("current evidence capture repeated registration resolution", calls)
	}
}
