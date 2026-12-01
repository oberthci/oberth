package gitcache

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

// forgeWaitLimit covers the SSH shim's ten-second dial and ten-second
// handshake, with ten seconds for the response and local checks. Head reads,
// object reads, refreshes and independent default proofs share this policy.
const forgeWaitLimit = 30 * time.Second

func (c *Cache) defaultProof(ctx context.Context, at sourcecontract.Revision, receiveID string) (sourcecontract.Ref, bool, error) {
	// Admission may already have spent its head wait. The entire proof gets
	// one independent bound, including registration and receive validation.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), forgeWaitLimit)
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
	head, err := c.proofHead(ctx, p, r, started)
	var empty *gitport.EmptyRepositoryError
	if post.Name != "" && errors.As(err, &empty) {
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
		reachable, err := c.ancestor(ctx, p, head.CommitSHA, post.CommitSHA)
		return post, reachable, err
	}
	reachable, err := c.reaches(ctx, p, at.Commit, head.CommitSHA)
	return head, reachable, err
}

func (c *Cache) proofHead(ctx context.Context, p string, r Remote, started time.Time) (sourcecontract.Ref, error) {
	store := c.root()
	key := forgeJobKey(p, "admission-head", r, "")
	// Reuse only an answer completed during this proof, never an older saved
	// answer or cached ref. recent's lower bound is inclusive.
	head, answered := store.answers.recent(key, c.config.Now(), started.Add(time.Nanosecond))
	var err error
	if !answered {
		head, err = store.forgeJob(ctx, key, func(ctx context.Context, _ *atomic.Bool) outcome {
			generation := store.answers.generation(p)
			head, err := store.remoteRef(ctx, p, r, r.DefaultBranch)
			store.answers.record(headRecord{key: key, store: p, generation: generation, at: c.config.Now()}, head, err)
			return outcome{head: head, err: err}
		})
	}
	if isAbsent(err) {
		err = store.absence(ctx, p, r, err)
	}
	if err == nil {
		err = c.headObject(ctx, ctx, r, head)
	}
	return head, err
}
