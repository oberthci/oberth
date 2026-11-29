package gitcache

import (
	"context"
	"errors"
	"slices"

	"github.com/oberthci/oberth/internal/sourcecontract"
)

// ReceivedDefaultAncestor proves a completed operator push's accepted default
// head. Forge publication follows CI, so require the post-push head to extend
// the fresh forge head instead. No saved gate answer authorizes credentials.
func (c *Cache) ReceivedDefaultAncestor(ctx context.Context, at sourcecontract.Revision, receiveID string) (sourcecontract.Ref, bool, error) {
	if receiveID == "" {
		return sourcecontract.Ref{}, false, nil
	}
	return c.defaultProof(ctx, at, receiveID)
}

type receivedCondition struct {
	revision         sourcecontract.Revision
	remote           Remote
	store, receiveID string
}

func (c *Cache) receivedProof(ctx context.Context, r Remote, post sourcecontract.Ref, result outcome) (bool, error) {
	reachable, err := c.ancestor(ctx, result.proof.store, result.head.CommitSHA, post.CommitSHA)
	if c.evidenceReady != nil {
		c.evidenceReady("ancestry")
	}
	if err == nil && !c.validEvidence(ctx, r, result) {
		return false, forgeRefusal(reasonEvidenceChanged, remedyEvidenceChanged, r.repository, superseded())
	}
	return reachable, err
}

func (c *Cache) receivedDefaultHead(ctx context.Context, q receivedCondition) (sourcecontract.Ref, error) {
	if err := c.lock(ctx, q.store); err != nil {
		return sourcecontract.Ref{}, err
	}
	defer c.unlock(q.store)
	r, err := readReservation(q.store)
	if err != nil {
		return sourcecontract.Ref{}, err
	}
	if r.Event.ID != q.receiveID || r.Event.Repository != q.revision.Repository || r.State != "ready" {
		return sourcecontract.Ref{}, refuse("receive condition identity")
	}
	if !q.applies(r) {
		return sourcecontract.Ref{}, nil
	}
	head, err := c.resolve(ctx, q.store, "", q.remote.DefaultBranch)
	if err != nil || head.CommitSHA != q.revision.Commit {
		return sourcecontract.Ref{}, errors.Join(err, refuse("receive condition head"))
	}
	return head, nil
}

func (q receivedCondition) applies(r Reservation) bool {
	_, prepared := r.Prepared[q.remote.DefaultBranch]
	return r.AllowDefault && prepared && slices.ContainsFunc(r.Event.Updates, func(u RefUpdate) bool {
		return u.Ref == q.remote.DefaultBranch && u.NewSHA == q.revision.Commit && r.Before[u.Ref] != u.NewSHA
	})
}
