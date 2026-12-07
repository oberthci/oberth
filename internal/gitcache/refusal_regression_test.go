package gitcache

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestRefusalConcurrentPublicationIsTemporary(t *testing.T) {
	c := &Cache{config: Config{Root: t.TempDir(), Upstream: func(context.Context, string) (Remote, error) {
		return Remote{URL: "/uncontacted/forge", DefaultBranch: "refs/heads/main"}, nil
	}}, gates: &repositoryGates{repos: map[string]chan struct{}{}}, answers: newHeadAnswers(), activeMu: &sync.Mutex{}}
	const repo = "forge/team/repo"
	p, err := c.path(repo)
	if err != nil {
		t.Fatal(err)
	}
	const ref = "refs/heads/topic"
	c.setPublication(p+"\x00"+ref, true)
	defer c.setPublication(p+"\x00"+ref, false)
	oid, previous := strings.Repeat("a", 40), ""
	_, err = c.Publish(t.Context(), model.Publication{ID: "pub", Actor: "actor", Repo: repo, Ref: ref, ObjectSHA: oid, CommitSHA: &oid, PreviousSHA: &previous})
	if err == nil {
		t.Fatal("busy publication was allowed")
	}
	t.Run("released-diagnosis", func(t *testing.T) {
		if !strings.Contains(err.Error(), reasonPublishing) {
			t.Fatal("busy cause hidden", err)
		}
	})
	t.Run("temporary-owner", func(t *testing.T) {
		e := publicerr.Classify(err)
		if e.Reason() != reasonPublishing || !e.Retryable() || e.Remedy() != remedyPublishing || len(e.Reason()) > 40 {
			t.Fatalf("known busy publication lost its temporary cause: code=%s owner=%s retryable=%v reason=%q", e.Code(), e.Owner(), e.Retryable(), e.Reason())
		}
	})
}
func TestRefusalSupersededEvidenceKeepsNamedReason(t *testing.T) {
	e := publicerr.Classify(forgeRefusal(reasonEvidenceChanged, remedyEvidenceChanged, "forge/team/repo", superseded()))
	if e.Reason() != reasonEvidenceChanged || !e.Retryable() {
		t.Fatalf("evidence invalidation lost diagnosis: code=%s owner=%s retryable=%v reason=%q; want=%q", e.Code(), e.Owner(), e.Retryable(), e.Reason(), reasonEvidenceChanged)
	}
}
func TestRefusalUnknownGitFailureRemainsPrivateAndPermanent(t *testing.T) {
	e := publicerr.Classify(forgeRefusal(reasonForgeFailed, remedyForgeFailed, "forge/team/repo", unavailable("forge", errors.New("private-SENTINEL"))))
	if e.Owner() != publicerr.OwnerInvariant || e.Retryable() || strings.Contains(e.Error(), "SENTINEL") {
		t.Fatal(e)
	}
}
