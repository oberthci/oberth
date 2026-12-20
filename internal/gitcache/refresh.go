package gitcache

import (
	"context"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/internal/gitport"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// RefreshInterval bounds how long demand reads reuse a forge snapshot or failure.
const RefreshInterval = 45 * time.Second

const refreshFailureFile = "oberth-refresh-failed"
const lookFile = "oberth-looked"

// refresh brings the forge's refs into the cache when its last refresh is older
// than RefreshInterval, and tells the cache's readers (RefChanged) which public
// refs that moved, whichever read caused it. Schedule reconciliation, the
// reader of those notices, refreshes quietly: a notice from inside it would
// wait for the reconciliation that sent it.
func (c *Cache) refresh(ctx context.Context, repo string, force bool) error {
	updates, err := c.refreshQuietly(ctx, repo, force)
	if err == nil {
		c.changed(ctx, repo, updates)
	}
	return err
}

// refreshQuietly waits at most forgeWaitLimit, within ctx, for the
// repository's forge fetch, starting one when none runs. The fetch runs under
// the cache lifetime and the background bound, one per repository at a time,
// so a fetch with much to transfer finishes even when no caller waits that
// long. A caller that stops waiting is told the forge copy is still updating
// on a forced refresh or once the forge starts sending a pack or completes
// its fetch. A fetch every caller left announces the refs it moved itself.
func (c *Cache) refreshQuietly(ctx context.Context, repo string, force bool) ([]RefUpdate, error) {
	if c.unscoped != nil {
		return c.unscoped.refreshQuietly(ctx, repo, force)
	}
	if c.config.Upstream == nil {
		return nil, nil
	}
	p, err := c.path(repo)
	if err != nil {
		return nil, err
	}
	if !force {
		if recent, err := c.recentRefresh(p); recent {
			return nil, err
		}
	}
	wait, cancel := context.WithTimeout(ctx, c.budgets.refreshWait)
	defer cancel()
	key := p + "/fetch"
	fetch := c.startFetch(ctx, repo, p, force)
	result, ended := c.awaitTransfer(wait, key, fetch)
	if !ended {
		if force {
			return nil, &gitport.FetchUnfinishedError{Cause: context.Cause(wait)}
		}
		return nil, unanswered(wait, fetch)
	}
	var refusal *RefusalError
	if !force && errors.As(result.err, &refusal) && refusal.Field == "pending receive" {
		// The pending receive owns the public inventory until it is settled;
		// an ordinary read is served the cache, a forced look learns why.
		return nil, nil
	}
	return result.updates, result.err
}

// startFetch joins or starts the refresh fetch of repository at p. A refresh
// that became recent while the fetch waited to start fetches nothing unless
// forced; a pending receive owns the public inventory until it is settled, so
// the fetch then moves nothing and each caller reads that as its own mode
// says; a forge failure is recorded only from the fetch's own outcome. The refs a fetch moved go to the cache's readers when
// no caller waited to take them, for the repository registered under the
// catalogue ID it started with.
func (c *Cache) startFetch(caller context.Context, repo, p string, force bool) *transfer {
	var registered int64
	run := func(ctx context.Context, sending *atomic.Bool) outcome {
		if !force {
			if recent, err := c.recentRefresh(p); recent {
				return outcome{err: err}
			}
		}
		remote, err := c.remote(ctx, repo)
		if err != nil {
			return outcome{err: err}
		}
		registered = remote.RepositoryID
		updates, err := c.fetch(ctx, fetchTarget{store: p, repo: repo, remote: remote, sending: sending})
		return outcome{updates: updates, err: c.recordRefreshResult(p, err)}
	}
	ended := func(ctx context.Context, result outcome, end ending) {
		if result.err == nil && len(result.updates) > 0 && end.unattended && sameRepository(registered, c.registeredID(ctx, repo)) {
			c.changed(ctx, repo, result.updates)
		}
	}
	return c.joinTransfer(p+"/fetch", gitport.PromotionFailureFrom(caller), run, ended) //nolint:contextcheck // The cache owns the fetch lifetime; only diagnostic ownership comes from caller.
}

func (c *Cache) recentRefresh(p string) (bool, error) {
	failed := readRefreshTime(filepath.Join(p, refreshFailureFile))
	if !failed.IsZero() && c.config.Now().Sub(failed) < RefreshInterval {
		return true, unavailable("forge", nil)
	}
	last := c.lastRefresh(p)
	return !last.IsZero() && c.config.Now().Sub(last) < RefreshInterval, nil
}

// recordRefreshResult records a forge failure, also one that ended at the
// background bound, unless the server is stopping: the next reads within
// RefreshInterval say the forge could not be reached instead of starting the
// whole transfer again.
func (c *Cache) recordRefreshResult(p string, err error) error {
	if err == nil {
		return nil
	}
	var outage *gitport.UnavailableError
	if c.ctx.Err() == nil && errors.As(err, &outage) && outage.Op == "forge" {
		if writeErr := writeDurable(filepath.Join(p, refreshFailureFile), []byte(c.config.Now().Format(time.RFC3339Nano))); writeErr != nil {
			return writeErr
		}
	}
	return err
}

// Inventory reuse keeps its original time when the trust binding is cleared.
// A nonempty incomplete binding is not a completed inventory record.
func (c *Cache) lastRefresh(p string) time.Time {
	stamp, identity := readRecord(filepath.Join(p, "oberth-refreshed"))
	if identity != "" && strings.Count(identity, "\x00") != 3 {
		return time.Time{}
	}
	return stamp
}
func readRefreshTime(p string) time.Time {
	last, _ := readRecord(p)
	return last
}

// readRecord reads a time record and the forge identity on its second line,
// if any.
func readRecord(p string) (time.Time, string) {
	data, err := os.ReadFile(p)
	if err != nil {
		return time.Time{}, ""
	}
	stamp, identity, _ := strings.Cut(string(data), "\n")
	last, _ := time.Parse(time.RFC3339Nano, stamp)
	return last, identity
}

// refreshedFrom is the forge identity the cache at p was last refreshed from.
func refreshedFrom(p string) string {
	_, identity := readRecord(filepath.Join(p, "oberth-refreshed"))
	return identity
}

// forgeIdentity binds the address, catalogue ID, default branch and SSH identity.
func forgeIdentity(r Remote) string {
	return r.URL + "\x00" + strconv.FormatInt(r.RepositoryID, 10) + "\x00" + r.DefaultBranch + "\x00" + r.IdentityFingerprint
}

// recordRefreshAt records a refresh from r's forge, which no forge failure
// within RefreshInterval then shadows.
func (c *Cache) recordRefreshAt(p string, r Remote, at time.Time) error {
	err := os.Remove(filepath.Join(p, refreshFailureFile))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return writeDurable(filepath.Join(p, "oberth-refreshed"), []byte(at.Format(time.RFC3339Nano)+"\n"+forgeIdentity(r)))
}

// RefreshRead permits cached reads only after a forge transport failure or
// while the repository's fetch still runs. Local storage and recovery
// failures remain errors; they cannot prove a usable cache.
func (c *Cache) RefreshRead(ctx context.Context, repo string, notice io.Writer) error {
	return c.cachedRead(ctx, repo, notice, c.refresh(ctx, repo, false))
}

// ResolveFresh resolves ref where a fetch would find it. A ref the cache has
// is read after the bounded refresh. A ref the cache lacks is looked for on
// the forge with one refresh that ignores the freshness interval, at most once
// per repository per RefreshInterval (lookDue); otherwise, and when the forge
// does not answer, the cached answer stands. It refreshes quietly; the caller
// reads the result itself.
func (c *Cache) ResolveFresh(ctx context.Context, repo, ref string) (gitport.Ref, error) {
	p, err := c.path(repo)
	if err != nil {
		return gitport.Ref{}, err
	}
	cached, err := c.ResolveRef(ctx, repo, ref)
	missing := isAbsent(err)
	if missing {
		due, lookErr := c.lookDue(ctx, p)
		if lookErr != nil {
			return gitport.Ref{}, lookErr
		}
		if !due {
			return cached, err
		}
	}
	_, err = c.refreshQuietly(ctx, repo, missing)
	if err = c.cachedRead(ctx, repo, nil, err); err != nil {
		return gitport.Ref{}, err
	}
	return c.ResolveRef(ctx, repo, ref)
}

// LookForMissing asks the forge for refs the cache lacks, under the same
// lookDue bound as ResolveFresh, and returns the public refs that moved. It
// refreshes quietly, so the caller hands the moves on, and returns an error
// if the fetch fails or the caller's wait expires.
func (c *Cache) LookForMissing(ctx context.Context, repo string) ([]RefUpdate, error) {
	p, err := c.path(repo)
	if err != nil {
		return nil, err
	}
	due, err := c.lookDue(ctx, p)
	if err != nil || !due {
		return nil, err
	}
	return c.refreshQuietly(ctx, repo, true)
}

// lookDue is the one bound on asking the forge for a ref the cache lacks: once
// per repository per RefreshInterval, whoever asks and however often. The look
// is recorded before the forge is asked, so a forge that never answers is not
// asked again within the interval either.
func (c *Cache) lookDue(ctx context.Context, p string) (bool, error) {
	slot := c.repositoryGate(p + "/look")
	if err := acquireContext(ctx, slot); err != nil {
		// A local gate wait, like every lock wait: no forge work was started.
		return false, err
	}
	defer func() { <-slot }()
	last := readRefreshTime(filepath.Join(p, lookFile))
	if !last.IsZero() && c.config.Now().Sub(last) < RefreshInterval {
		return false, nil
	}
	return true, writeDurable(filepath.Join(p, lookFile), []byte(c.config.Now().Format(time.RFC3339Nano)))
}

// cachedRead serves the cache after a forge that did not answer, or while the
// repository's fetch still runs, and says which with the cache's age.
func (c *Cache) cachedRead(ctx context.Context, repo string, notice io.Writer, err error) error {
	var outage *gitport.UnavailableError
	var updating *gitport.FetchUnfinishedError
	forge := errors.As(err, &outage) && outage.Op == "forge"
	if !forge && !errors.As(err, &updating) || ctx.Err() != nil {
		return err
	}
	p, pathErr := c.path(repo)
	if pathErr != nil {
		return pathErr
	}
	age := "unknown"
	if last := c.lastRefresh(p); !last.IsZero() {
		age = max(time.Duration(0), c.config.Now().Sub(last)).Round(time.Second).String()
	}
	line := gitport.ForgeCacheNotice + age + "."
	reason, detail := gitport.ForgeStatusReason, repo+": "+gitport.ForgeOperatorRemedy+" "+line
	if !forge {
		line = gitport.ForgeUpdatingNotice + age + "."
		reason, detail = reasonForgeUpdating, line
	}
	if c.config.Log != nil {
		c.config.Log(reason, detail)
	}
	if notice != nil {
		_, err = fmt.Fprintln(notice, line)
		return err
	}
	return nil
}
