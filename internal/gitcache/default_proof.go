package gitcache

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func (c *Cache) defaultProof(ctx context.Context, at sourcecontract.Revision, receiveID string) (sourcecontract.Ref, bool, error) {
	// Admission may already have spent its head wait. The entire proof gets
	// one independent bound, including registration and receive validation.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.budgets.refreshWait)
	defer cancel()
	started := c.config.Now()
	r, p, err := c.pinProducer(ctx, at)
	if err != nil || r.RepositoryID == 0 {
		return sourcecontract.Ref{}, false, err
	}
	var post sourcecontract.Ref
	if receiveID != "" {
		post, err = c.receivedDefaultHead(ctx, receivedCondition{revision: at, remote: r, store: p, receiveID: receiveID})
		if err != nil {
			return sourcecontract.Ref{}, false, err
		}
	}
	result := c.proofHead(ctx, p, r, started)
	head, err := result.head, result.err
	var empty *gitport.EmptyRepositoryError
	if post.Name != "" && errors.As(err, &empty) {
		if !c.validEvidence(ctx, r, result) {
			return sourcecontract.Ref{}, false, superseded()
		}
		return post, true, nil
	}
	if forgeError(err) {
		return sourcecontract.Ref{}, false, forgeRefusal(reasonReleaseHead, remedyReleaseHead, at.Repository, err)
	}
	if isAbsent(err) {
		return sourcecontract.Ref{}, false, nil
	}
	if err != nil {
		return sourcecontract.Ref{}, false, err
	}
	if post.Name != "" {
		reachable, err := c.receivedProof(ctx, r, post, result)
		return post, reachable, err
	}
	reachable, err := c.proofAncestor(ctx, r, at.Commit, result)
	return head, reachable, err
}

func (c *Cache) proofHead(ctx context.Context, p string, r Remote, started time.Time) outcome {
	store := c.root()
	key := forgeJobKey(p, "admission-head", r, "")
	// Reuse only an answer completed during this proof, never an older saved
	// answer or cached ref. Keep the same admission job and the one proof bound.
	result := store.currentEvidence(ctx, p, r)
	if result.cached || !result.proof.at.After(started) {
		job := store.joinTransfer(key, gitport.PromotionFailureFrom(ctx), func(ctx context.Context, _ *atomic.Bool) outcome { //nolint:contextcheck // The cache lifetime owns the shared head read.
			return store.readHead(ctx, p, r)
		}, noEnd)
		var ended bool
		result, ended = store.awaitTransfer(ctx, key, job)
		if !ended {
			return outcome{err: unanswered(ctx, job)}
		}
	}
	if isAbsent(result.err) {
		result.err = store.absence(ctx, p, r, result.err)
	}
	if result.err != nil {
		return result
	}
	if !c.validEvidence(ctx, r, result) {
		return outcome{err: superseded()}
	}
	if err := c.headObject(ctx, ctx, r, result); err != nil {
		return outcome{err: err}
	}
	return c.carriedProof(ctx, r, result)
}
