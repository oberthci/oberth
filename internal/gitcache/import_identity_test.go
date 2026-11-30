//go:build linux

package gitcache

import (
	"context"
	"errors"
	"testing"
)

func TestImportResolvesIdentityOutsideEvidenceMutex(t *testing.T) {
	x := newAncestryIdentityFixture(t)
	c := x.cache
	c.answers = newHeadAnswers()
	stopped := errors.New("identity unavailable")
	held := false
	c.config.Upstream = func(context.Context, string) (Remote, error) {
		if !c.answers.mu.TryLock() {
			held = true
		} else {
			c.answers.mu.Unlock()
		}
		return Remote{}, stopped
	}
	_, err := c.importSnapshot(t.Context(), fetchTarget{store: x.root}, snapshotImport{})
	if !errors.Is(err, stopped) {
		t.Fatal("physical identity failure lost", err)
	}
	if held {
		t.Fatal("physical identity resolution held the evidence mutex")
	}
}

func TestImportFencesRegistrationChangedDuringIdentityRead(t *testing.T) {
	x := newAncestryIdentityFixture(t)
	c := x.cache
	c.answers = newHeadAnswers()
	r := Remote{repository: "origin/team/producer", URL: "ssh://git@forge.oberth.ci/team/producer.git", RepositoryID: 1, DefaultBranch: "refs/heads/main"}
	s := &headState{identity: proofIdentity(r)}
	c.answers.stores[x.root] = s
	c.config.Upstream = func(context.Context, string) (Remote, error) {
		c.registrationBoundary(r.repository, true)
		c.registrationBoundary(r.repository, false)
		return r, nil
	}
	_, err := c.importSnapshot(t.Context(), fetchTarget{store: x.root, remote: r}, snapshotImport{proof: s.token(x.root)})
	if err == nil || s.generation != 0 {
		t.Fatal("import reserved a generation across the registration receipt", err, s.generation)
	}
}
