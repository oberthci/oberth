package gitcache

import (
	"context"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/publicerr"
)

// cacheTrustWindow is how recently the cache must have been refreshed from a
// forge for its default head to decide an admission read the forge was too
// slow or unreachable to answer: a commit removed from the default branch
// upstream stays admissible at most this long while the forge is away.
const cacheTrustWindow = 15 * time.Minute

// forgeError reports whether err is a forge outcome: it did not answer in
// time, is still sending, or could not be read.
func forgeError(err error) bool {
	var outage *gitport.UnavailableError
	var updating *gitport.FetchUnfinishedError
	return errors.As(err, &updating) || errors.As(err, &outage) && outage.Op == "forge"
}

// forgeSlow reports whether a forge outcome says only that the forge was slow
// or unreachable: the caller stopped waiting, the copy is still updating, the
// command ran to its own bound, or the transport reached no server or lost
// it. A refused host key or identity, or a forge that answered with an
// error, is not slow.
func forgeSlow(err error) bool {
	var updating *gitport.FetchUnfinishedError
	if errors.As(err, &updating) {
		return true
	}
	var outage *gitport.UnavailableError
	if !errors.As(err, &outage) || outage.Op != "forge" || outage.Cause == nil {
		return false
	}
	return errors.Is(outage.Cause, context.DeadlineExceeded) || gitssh.TransportFailure(outage.Cause.Error())
}

// forgeRefused reports whether a forge outcome is a refusal: a refused host
// key, identity, pin or Git command. Any other failure that is not slow (a
// connection ended before Git began, an unknown answer, a local fault) is
// neither a refusal nor a transport failure.
func forgeRefused(err error) bool {
	var outage *gitport.UnavailableError
	return errors.As(err, &outage) && outage.Op == "forge" && outage.Cause != nil && gitssh.RefusalFailure(outage.Cause.Error())
}

// lateForge classifies a read without eligible completed evidence. Only
// transport slowness starts the existing late demand refresh.
func (c *Cache) lateForge(ctx context.Context, r Remote, err error) error {
	switch {
	case forgeSlow(err):
	case forgeRefused(err):
		return forgeRefusal(reasonForgeRefused, gitport.ForgeOperatorRemedy, r.repository, err)
	default:
		return forgeRefusal(reasonForgeFailed, remedyForgeFailed, r.repository, err)
	}
	c.follow(ctx, r.repository)
	return forgeRefusal(reasonForgeSilent, remedyForgeSilent, r.repository, err)
}

// trustedCache reports whether the cache at p was refreshed from r's forge
// (its address and catalogue ID) within cacheTrustWindow, so its default head
// may decide without the forge. A refresh from another address never counts,
// nor one recorded after now (a clock that stepped back).
func (c *Cache) trustedCache(p string, r Remote) bool {
	last := c.lastRefresh(p)
	if last.IsZero() || refreshedFrom(p) != forgeIdentity(r) {
		return false
	}
	age := c.config.Now().Sub(last)
	return age >= 0 && age <= cacheTrustWindow
}

// forgeRefusal refuses a head read naming repo's forge. A forge that answered
// and is still sending keeps saying so.
// follow starts or joins repo's refresh fetch without waiting for it; the
// refs it moves reach the cache's readers when it ends.
func (c *Cache) follow(ctx context.Context, repo string) {
	now, cancel := context.WithTimeout(ctx, 0)
	defer cancel()
	if updates, err := c.root().refreshQuietly(now, repo, false); err == nil {
		c.changed(ctx, repo, updates)
	}
}

func forgeRefusal(reason, remedy, repo string, cause error) error {
	var outage *gitport.UnavailableError
	if errors.As(cause, &outage) && outage.DeniedKey != "" {
		return outage
	}
	var updating *gitport.FetchUnfinishedError
	if errors.As(cause, &updating) {
		reason, remedy = gitport.FetchUnfinishedReason, gitport.FetchUnfinishedRemedy
	} else if diagnosed := publicerr.Classify(cause); diagnosed != nil && !diagnosed.Retryable() {
		diagnosed.Detail = "Forge of " + repo + ". " + diagnosed.Detail
		return diagnosed
	}
	refusal := publicerr.New(publicerr.Unavailable, reason, remedy, cause)
	refusal.Detail = "Forge of " + repo + "."
	return refusal
}

// DefaultHead reads the forge's default head of repo for a default-branch or
// tag push, under the pin rule: its forge reads are repository jobs, the
// caller waits at most the head wait, and a slow forge is accepted while the
// cache was refreshed from it within cacheTrustWindow.
func (c *Cache) DefaultHead(ctx context.Context, repo string) error {
	p, err := c.path(repo)
	if err != nil {
		return err
	}
	r, err := c.remote(ctx, repo)
	if err != nil {
		return err
	}
	limit := c.budgets.refreshWait
	result := c.currentEvidence(ctx, p, r)
	if c.trustedCache(p, r) || result.err == nil && result.proof.store != "" {
		limit = c.budgets.headWait
	}
	result, _ = c.admissionProof(ctx, p, r, limit)
	return result.err
}
