package gitcache

import (
	"context"
	"errors"
	"path/filepath"
	"time"
)

// A pin's lookup is fenced by registration scope versions through its final
// comparison. Full transfers additionally recheck the imported identity.
func (c *Cache) matchRegistration(ctx context.Context, r Remote) error {
	if !c.registrationMatches(r) {
		return superseded()
	}
	if r.producerLookup {
		return nil
	}
	return c.verifyUpstream(ctx, r)
}

func (c *Cache) verifyUpstream(ctx context.Context, r Remote) error {
	current, err := c.config.Upstream(ctx, r.repository)
	if err != nil {
		return errors.Join(unavailable("refresh", errUpstreamUnread), err)
	}
	if forgeIdentity(current) != forgeIdentity(r) {
		return unavailable("refresh", errUpstreamMoved)
	}
	return nil
}

// Completed proofs need only their existing metadata owner. A writer clears
// them before releasing that owner for disk work, while keeping the repository
// gate: no new head token can then be captured until publication is complete.
func (c *Cache) validEvidence(ctx context.Context, r Remote, result outcome) bool {
	return c.evidenceError(ctx, r, result) == nil
}

func (c *Cache) evidenceError(ctx context.Context, r Remote, result outcome) error {
	if ctx.Err() != nil {
		return unavailable("refresh", context.Cause(ctx))
	}
	if c.ctx.Err() != nil {
		return unavailable("cache", context.Cause(c.ctx)) //nolint:contextcheck // Cache shutdown has its own lifetime and cause.
	}
	c.answers.mu.Lock()
	defer c.answers.mu.Unlock()
	s := c.answers.stores[result.proof.store]
	if s == nil || result.proof.identity != proofIdentity(r) || !s.usable(result, c.config.Now()) {
		return superseded()
	}
	if err := c.matchRegistration(ctx, r); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return unavailable("refresh", context.Cause(ctx))
	}
	if !c.snapshotCurrent(r, result) {
		return superseded()
	}
	return nil
}

func (c *Cache) snapshotCurrent(r Remote, result outcome) bool {
	if !result.cached {
		return true
	}
	at, identity := readRecord(filepath.Join(result.proof.store, "oberth-refreshed"))
	return at.Equal(result.proof.at) && identity == forgeIdentity(r)
}

// Select only completed evidence. In-progress or failed imports leave none;
// reading here never joins their disk work or reloads an invalidated snapshot.
func (c *Cache) currentEvidence(ctx context.Context, p string, r Remote) outcome {
	if ctx.Err() != nil {
		return outcome{err: unavailable("cache", context.Cause(ctx))}
	}
	if c.ctx.Err() != nil {
		return outcome{err: unavailable("cache", context.Cause(c.ctx))} //nolint:contextcheck // Cache shutdown has its own lifetime and cause.
	}
	c.answers.mu.Lock()
	defer c.answers.mu.Unlock()
	s := c.answers.stores[p]
	if s == nil || s.identity != proofIdentity(r) {
		return outcome{}
	}
	result := s.current(c.config.Now())
	if result.proof.store == "" || !c.snapshotCurrent(r, result) {
		return outcome{}
	}
	if err := c.matchRegistration(ctx, r); err != nil {
		return outcome{err: err}
	}
	return result
}

var errEvidenceSuperseded = errors.New("the forge evidence was superseded")

func superseded() error { return unavailable("refresh", errEvidenceSuperseded) }

func (c *Cache) admissionProof(ctx context.Context, p string, r Remote, limit time.Duration) (outcome, error) {
	wait, cancel := context.WithTimeout(ctx, c.budgets.refreshWait)
	defer cancel()
	result := c.root().headRead(wait, p, r, limit)
	var late error
	if forgeSlow(result.err) {
		late = result.err
	}
	result, selected := c.selectAdmission(ctx, r, result)
	if result.err != nil {
		return c.admissionFailure(ctx, wait, r, result), late
	}
	err := c.headObject(ctx, wait, r, result)
	if c.validEvidence(ctx, r, result) {
		result.err = err
		return c.admissionFailure(ctx, wait, r, result), late
	}
	if !selected {
		return c.completedAdmission(ctx, r), late
	}
	if err == nil {
		return c.carriedProof(ctx, r, result), late
	}
	result.err = err
	return c.admissionFailure(ctx, wait, r, result), late
}

func (c *Cache) admissionFailure(ctx, wait context.Context, r Remote, result outcome) outcome {
	if isAbsent(result.err) {
		result.err = c.absence(wait, result.proof.store, r, result.err)
	}
	if !forgeError(result.err) {
		return result
	}
	if result.head.ObjectSHA != "" {
		result.err = forgeRefusal(reasonForgeSilent, remedyForgeSilent, r.repository, result.err)
	} else {
		result.err = c.lateForge(ctx, r, result.err)
	}
	return result
}

// A superseded materialization may select one completed proof, without
// starting another transfer to repair that selection.
func (c *Cache) completedAdmission(ctx context.Context, r Remote) outcome {
	p, err := c.path(r.repository)
	if err != nil {
		return outcome{err: err}
	}
	current := c.currentEvidence(ctx, p, r)
	if current.err != nil {
		if forgeError(current.err) {
			current.err = c.lateForge(ctx, r, current.err)
		}
		return current
	}
	if current.proof.store == "" || !c.validEvidence(ctx, r, current) || !c.has(ctx, p, current.head.ObjectSHA) {
		return outcome{err: superseded()}
	}
	return current
}

func (c *Cache) selectAdmission(ctx context.Context, r Remote, result outcome) (outcome, bool) {
	p, err := c.path(r.repository)
	if err != nil {
		return outcome{err: err}, false
	}
	stale := result.proof.store != "" && !c.validEvidence(ctx, r, result)
	if !stale && (!forgeSlow(result.err) || result.head.ObjectSHA != "") {
		return result, false
	}
	current := c.currentEvidence(ctx, p, r)
	if current.proof.store != "" || current.err != nil {
		return current, true
	}
	if stale {
		return outcome{err: superseded()}, true
	}
	return outcome{err: c.lateForge(ctx, r, result.err)}, true
}

func (c *Cache) proofAncestor(ctx context.Context, r Remote, at string, result outcome) (bool, error) {
	reachable, err := c.reaches(ctx, result.proof.store, at, result.head.CommitSHA)
	if err != nil {
		return false, err
	}
	if c.evidenceReady != nil {
		c.evidenceReady("ancestry")
	}
	if !c.validEvidence(ctx, r, result) {
		if ctx.Err() != nil {
			return false, context.Cause(ctx)
		}
		if c.ctx.Err() != nil {
			return false, unavailable("cache", context.Cause(c.ctx)) //nolint:contextcheck // Cache shutdown has its own lifetime and cause.
		}
		return false, forgeRefusal(reasonEvidenceChanged, remedyEvidenceChanged, r.repository, superseded())
	}
	return reachable, nil
}

func (c *Cache) readHead(ctx context.Context, p string, r Remote) outcome {
	proof, err := c.beginEvidence(ctx, p, r)
	if err != nil {
		return outcome{err: err}
	}
	head, err := c.remoteRef(ctx, p, r, r.DefaultBranch)
	proof.at = c.config.Now()
	return c.recordHead(ctx, r, outcome{head: head, err: err, proof: proof})
}

func (c *Cache) followHead(ctx context.Context, r Remote, result outcome) {
	if result.err != nil || !c.validEvidence(ctx, r, result) || c.has(ctx, result.proof.store, result.head.ObjectSHA) {
		return
	}
	p := result.proof.store
	key := forgeJobKey(p, "object", r, result.head.ObjectSHA)
	c.leave(key, c.joinTransfer(key, r.promotionFailure, c.objectRun(p, r, result), noEnd)) //nolint:contextcheck // The cache lifetime owns the fetch.
}

// Policy consumers can carry their own live observation across a compatible
// import, but cannot substitute another saved answer for that read.
func (c *Cache) carriedProof(ctx context.Context, r Remote, result outcome) outcome {
	err := c.evidenceError(ctx, r, result)
	if err == nil {
		return result
	}
	if !errors.Is(err, errEvidenceSuperseded) {
		return outcome{err: err}
	}
	current := c.currentEvidence(ctx, result.proof.store, r)
	if current.err != nil && current.proof.store == "" {
		return current
	}
	if !current.cached && sameHead(current.head, result.head) && current.proof.serial == result.proof.serial && current.proof.at.Equal(result.proof.at) {
		if err := c.evidenceError(ctx, r, current); err != nil {
			return outcome{err: err}
		}
		return current
	}
	return outcome{err: superseded()}
}
