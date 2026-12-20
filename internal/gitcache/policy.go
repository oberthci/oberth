package gitcache

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
)

// policyHead reads the forge's current default head of repo and makes sure
// its object is in the cache, for release admission, a publication's
// predecessor, the promotion policy and a default-ref checkout. Each forge
// command runs as a job of the repository and its forge
// identity under the cache lifetime, joined only by callers whose
// registration names the same forge and branch, so a caller's deadline never
// kills it. A caller waits at most the refresh wait within ctx; one that stops
// waiting is told the forge did not answer, or that its copy is still
// updating once the forge is sending. An absent default branch is told from
// an empty forge within the same job, so an unfinished listing is an outage.
func (c *Cache) policyHead(ctx context.Context, repo string, r Remote) (gitport.Ref, error) {
	p, err := c.path(repo)
	if err != nil {
		return gitport.Ref{}, err
	}
	result := c.policyProof(ctx, p, r)
	return result.head, result.err
}

func (c *Cache) policyProof(ctx context.Context, p string, r Remote) outcome {
	// All observations share the existing refresh wait, capped by the request.
	wait, cancel := context.WithTimeout(ctx, c.budgets.refreshWait)
	defer cancel()
	for {
		result := c.readPolicyProof(wait, p, r)
		if !errors.Is(result.err, errEvidenceSuperseded) {
			return result
		}
		if err := c.readAgain(wait, r, result.err); err != nil {
			return outcome{err: err}
		}
	}
}

// readAgain returns nil when a live read of r that ended in superseded, an
// error of superseded evidence, may run again: within wait and while r is
// still registered. A spent wait is a refresh outage with the wait's cause.
func (c *Cache) readAgain(wait context.Context, r Remote, superseded error) error {
	current, err := c.lookupRegistration(wait, r.repository)
	if wait.Err() != nil {
		return unavailable("refresh", context.Cause(wait))
	}
	if err != nil || current.registration != r.registration || forgeIdentity(current) != forgeIdentity(r) {
		return superseded
	}
	return nil
}

// liveRemote refreshes repo before a live head read and returns its
// registration. A publication can supersede that refresh as well as the head
// read after it, so a superseded refresh runs again within one refresh wait.
func (c *Cache) liveRemote(ctx context.Context, repo string) (Remote, error) {
	wait, cancel := context.WithTimeout(ctx, c.budgets.refreshWait)
	defer cancel()
	r, err := c.remote(wait, repo)
	if err != nil {
		return r, err
	}
	for {
		updates, err := c.refreshQuietly(wait, repo, false)
		if err == nil {
			c.changed(ctx, repo, updates)
			return c.remote(ctx, repo)
		}
		if !errors.Is(err, errEvidenceSuperseded) {
			return Remote{}, err
		}
		if err = c.readAgain(wait, r, err); err != nil {
			return Remote{}, err
		}
	}
}

func (c *Cache) readPolicyProof(ctx context.Context, p string, r Remote) outcome {
	store := c.root()
	key := forgeJobKey(p, "head", r, "")
	run := func(ctx context.Context, _ *atomic.Bool) outcome {
		result := store.readHead(ctx, p, r)
		if isAbsent(result.err) {
			result.err = store.policyAbsence(ctx, p, r)
		}
		return result
	}
	job := store.joinTransfer(key, gitport.PromotionFailureFrom(ctx), run, noEnd) //nolint:contextcheck // The cache lifetime owns the job.
	result, ended := store.awaitTransfer(ctx, key, job)
	if !ended {
		return outcome{err: unanswered(ctx, job)}
	}
	if result.err != nil && !policyAbsenceAnswer(result.err) {
		return result
	}
	if err := c.evidenceError(ctx, r, result); err != nil {
		return outcome{err: err}
	}
	if result.err != nil {
		return result
	}
	if err := c.headObject(ctx, ctx, r, result); err != nil {
		result.err = err
		return result
	}
	return c.carriedProof(ctx, r, result)
}

func policyAbsenceAnswer(err error) bool {
	var empty *gitport.EmptyRepositoryError
	var lost *gitport.ForgeHistoryLostError
	var refused *RefusalError
	return errors.As(err, &empty) || errors.As(err, &lost) || errors.As(err, &refused) && refused.reason == reasonDeletedDefault
}

// headObject makes sure the object of the forge's head is in the cache: an
// object the cache has needs no transfer; otherwise the repository's refresh
// fetch (it tells the cache's readers which refs it moved, so the producer's
// schedules follow) and then a fetch of a head the refresh did not bring.
// The cache is read under ctx, the forge waited for within wait.
func (c *Cache) headObject(ctx, wait context.Context, r Remote, result outcome) error {
	if c.evidenceReady != nil {
		c.evidenceReady("head object")
	}
	head := result.head
	p, err := c.path(r.repository)
	if err != nil || c.has(ctx, p, head.ObjectSHA) {
		return err
	}
	var updating *gitport.FetchUnfinishedError
	if err = c.refresh(wait, r.repository, false); errors.As(err, &updating) {
		return err
	}
	result = c.carriedProof(ctx, r, result)
	if result.err != nil {
		return result.err
	}
	if c.has(ctx, p, head.ObjectSHA) {
		return nil
	}
	_, err = c.forgeJob(wait, forgeJobKey(p, "object", r, head.ObjectSHA), c.root().objectRun(p, r, result))
	return err
}

// headRead reads r's default head for an admission decision as a job of its
// forge identity and keeps the answer (headAnswers). A caller whose wait ends first decides from the
// answer kept within cacheTrustWindow, as from one the forge just gave, and
// otherwise is told the forge did not answer. A read that ends after every
// caller left starts the fetch of a head object the store lacks, so a retry
// finds it. c is the root cache.
func (c *Cache) headRead(ctx context.Context, p string, r Remote, limit time.Duration) outcome {
	wait, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	key := forgeJobKey(p, "admission-head", r, "")
	run := func(ctx context.Context, _ *atomic.Bool) outcome {
		return c.readHead(ctx, p, r)
	}
	ended := func(ctx context.Context, result outcome, end ending) {
		if end.unattended {
			c.followHead(ctx, r, result)
		}
	}
	job := c.joinTransfer(key, gitport.PromotionFailureFrom(ctx), run, ended) //nolint:contextcheck // The cache lifetime owns the job, not the caller who waits for it.
	if limit <= c.budgets.headWait && c.unansweredRead(job) {
		// An earlier caller already waited its whole head wait for this read
		// in vain: the forge is not answering in time, so a later caller (a
		// retry) decides at once instead of waiting again. A caller that needs
		// a live answer still waits, even after a cached caller left.
		var expired context.CancelFunc
		wait, expired = context.WithTimeout(wait, 0)
		defer expired()
	}
	if result, done := c.awaitTransfer(wait, key, job); done {
		return result
	}
	if ctx.Err() == nil && errors.Is(context.Cause(wait), context.DeadlineExceeded) {
		// Only a caller whose own head wait ran out, its context still live,
		// marks the read: one whose request ended early says nothing about
		// the forge.
		c.markUnanswered(job)
	}
	if limit <= c.budgets.headWait {
		current := c.currentEvidence(ctx, p, r)
		if current.proof.store != "" || current.err != nil {
			return current
		}
	}
	return outcome{err: unanswered(wait, job)}
}

// objectRun fetches the forge's head object oid into the store at p.
func (c *Cache) objectRun(p string, r Remote, result outcome) func(context.Context, *atomic.Bool) outcome {
	return func(ctx context.Context, sending *atomic.Bool) outcome {
		if err := c.evidenceError(ctx, r, result); err != nil {
			return outcome{err: err}
		}
		return outcome{err: c.fetchHeadObject(ctx, p, r, fetchedObject{oid: result.head.ObjectSHA, sending: sending, proof: result.proof})}
	}
}

func noEnd(context.Context, outcome, ending) {}

// absence follows a forge that answered that the default branch is absent
// with the listing that tells an empty forge from a deleted default branch.
// The forge has answered: a listing that does not finish or fails keeps that
// answer, so no caller decides from the cache.
func (c *Cache) absence(ctx context.Context, p string, r Remote, absent error) error {
	store := c.root()
	_, err := c.forgeJob(ctx, forgeJobKey(p, "absence", r, ""), func(ctx context.Context, _ *atomic.Bool) outcome {
		return outcome{err: store.policyAbsence(ctx, p, r)}
	})
	if forgeError(err) {
		return absent
	}
	return err
}

// root is the cache whose store a forge job writes: a receive-scoped copy's
// jobs outlive the receive, so they never run in its quarantine.
func (c *Cache) root() *Cache {
	if c.unscoped != nil {
		return c.unscoped
	}
	return c
}

// forgeJob joins or starts the forge job of key and waits for it within ctx.
// A caller that stops waiting leaves the job running.
func (c *Cache) forgeJob(ctx context.Context, key string, run func(context.Context, *atomic.Bool) outcome) (gitport.Ref, error) {
	job := c.root().joinTransfer(key, gitport.PromotionFailureFrom(ctx), run, noEnd) //nolint:contextcheck // The cache lifetime owns the job, not the caller who waits for it.
	result, ended := c.root().awaitTransfer(ctx, key, job)
	if !ended {
		return gitport.Ref{}, unanswered(ctx, job)
	}
	return result.head, result.err
}

// unanswered is a caller's outcome when it stopped waiting for job: the forge
// copy is still updating once the forge is sending, and otherwise the forge
// did not answer.
func unanswered(ctx context.Context, job *transfer) error {
	if job.sending.Load() {
		return &gitport.FetchUnfinishedError{Cause: context.Cause(ctx)}
	}
	return unavailable("forge", context.Cause(ctx))
}

// has reports whether the cache holds object oid; a failed check counts as
// absent, so the forge is asked.
func (c *Cache) has(ctx context.Context, p, oid string) bool {
	return c.run(ctx, command{dir: p, args: []string{"cat-file", "-e", oid}}) == nil
}

func (c *Cache) policyAbsence(ctx context.Context, p string, r Remote) error {
	data, err := c.capture(
		ctx,
		command{
			dir:    p,
			args:   []string{"ls-remote", "--", r.URL, "refs/heads/*", "refs/tags/*"},
			remote: &r,
		},
		2<<20,
	)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return c.emptyForge(ctx, p)
	}
	return &RefusalError{reason: reasonDeletedDefault, remedy: remedyDeletedDefault, Field: r.DefaultBranch}
}
func (c *Cache) checkDefault(ctx context.Context, p, repo string, r Remote) (gitport.Ref, error) {
	head, err := c.resolve(ctx, p, repo, r.DefaultBranch)
	if isAbsent(err) {
		err = c.policyAbsence(ctx, p, r)
	}
	return head, err
}
