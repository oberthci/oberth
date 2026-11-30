package gitcache

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

// headDeadline is how long an ordinary pin waits for the forge's default
// head before it may use a cached head. A slower read continues in the background, and
// several slow producers still fit in a push's 30-second admission and in a
// rerun's 10-second request bound.
const headDeadline = 3 * time.Second

// proofDeadline allows the SSH shim's ten-second dial and ten-second
// handshake, plus the head response and local ancestry check.
const proofDeadline = 30 * time.Second

// Pin reads producer identity and fresh ancestry; it creates no retention refs.
// ReceiveSource uses the same read in quarantine without importing pushed data.
func (c *Cache) Pin(ctx context.Context, at sourcecontract.Revision) (int64, bool, error) {
	id, _, reachable, err := c.defaultAncestor(ctx, at)
	return id, reachable, err
}

// DefaultAncestor requires a live forge head for release admission. It never
// uses cached refs or saved admission answers to authorize a release.
func (c *Cache) DefaultAncestor(ctx context.Context, at sourcecontract.Revision) (sourcecontract.Ref, bool, error) {
	started := c.config.Now()
	r, p, err := c.pinProducer(ctx, at)
	if err != nil || r.RepositoryID == 0 {
		return sourcecontract.Ref{}, false, err
	}
	// Admission may already have spent its head wait. Complete the same live
	// read within its own SSH-sized bound instead of starting another exchange.
	wait, cancel := context.WithTimeout(context.WithoutCancel(ctx), proofDeadline)
	defer cancel()
	store := c.root()
	key := forgeJobKey(p, "admission-head", r, "")
	// Reuse only an answer completed during this proof, never an older saved
	// answer or cached ref. recent's lower bound is inclusive.
	head, answered := store.answers.recent(key, c.config.Now(), started.Add(time.Nanosecond))
	if !answered {
		head, err = store.forgeJob(wait, key, func(ctx context.Context, _ *atomic.Bool) outcome {
			generation := store.answers.generation(p)
			head, err := store.remoteRef(ctx, p, r, r.DefaultBranch)
			store.answers.record(headRecord{key: key, store: p, generation: generation, at: c.config.Now()}, head, err)
			return outcome{head: head, err: err}
		})
	}
	if isAbsent(err) {
		err = store.absence(wait, p, r, err)
	}
	if err == nil {
		err = c.headObject(wait, wait, r, head)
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
	reachable, err := c.reaches(wait, p, at.Commit, head.CommitSHA)
	return head, reachable, err
}

// defaultAncestor decides from the forge's default head (admissionHead). Only
// a head read that gave no head leaves the decision to the head the cache
// holds, and only for a commit that head reaches.
func (c *Cache) defaultAncestor(ctx context.Context, at sourcecontract.Revision) (int64, sourcecontract.Ref, bool, error) {
	r, p, err := c.pinProducer(ctx, at)
	if err != nil || r.RepositoryID == 0 {
		return 0, sourcecontract.Ref{}, false, err
	}
	head, late, err := c.admissionHead(ctx, p, r)
	if late != nil {
		if held, reachable := c.heldAncestor(ctx, p, r.DefaultBranch, at.Commit); reachable {
			return r.RepositoryID, held, true, nil
		}
		return r.RepositoryID, sourcecontract.Ref{}, false, forgeRefusal(reasonForgeSilent, remedyForgeSilent, at.Repository, late)
	}
	if isAbsent(err) {
		return r.RepositoryID, sourcecontract.Ref{}, false, nil
	}
	if err != nil {
		return r.RepositoryID, sourcecontract.Ref{}, false, err
	}
	reachable, err := c.reaches(ctx, p, at.Commit, head.CommitSHA)
	return r.RepositoryID, head, reachable, err
}

// ownPin can use the pushed default head or a recently refreshed cached head.
// Other pins read the live default head under the usual admission deadline.
func (c *Cache) ownPin(ctx context.Context, at sourcecontract.Revision, updates []RefUpdate) (int64, bool, error) {
	r, p, err := c.pinProducer(ctx, at)
	if err != nil || r.RepositoryID == 0 {
		return 0, false, err
	}
	for _, u := range updates {
		if u.Ref != r.DefaultBranch || u.NewSHA == "" {
			continue
		}
		if reachable, err := c.reaches(ctx, p, at.Commit, u.NewSHA); err != nil || reachable {
			return r.RepositoryID, reachable, err
		}
	}
	if c.trustedCache(p, r) {
		if _, reachable := c.heldAncestor(ctx, p, r.DefaultBranch, at.Commit); reachable {
			return r.RepositoryID, true, nil
		}
	}
	id, _, reachable, err := c.defaultAncestor(ctx, at)
	return id, reachable, err
}

func (c *Cache) pinProducer(ctx context.Context, at sourcecontract.Revision) (Remote, string, error) {
	if err := at.Validate(); err != nil {
		return Remote{}, "", err
	}
	if err := ctx.Err(); err != nil {
		return Remote{}, "", context.Cause(ctx)
	}
	r, err := c.producer(ctx, at.Repository)
	if err != nil || r.RepositoryID == 0 {
		return Remote{}, "", err
	}
	p, err := c.path(at.Repository)
	return r, p, err
}

// heldAncestor reports whether commit is reachable from the default head the
// cache holds, and that head.
func (c *Cache) heldAncestor(ctx context.Context, p, branch, commit string) (sourcecontract.Ref, bool) {
	head, err := c.trackedHead(ctx, p, branch)
	if err != nil {
		return sourcecontract.Ref{}, false
	}
	reachable, err := c.reaches(ctx, p, commit, head.CommitSHA)
	return head, err == nil && reachable
}

// trackedHead is the forge's default head as the cache last saw it: its
// tracking ref, which the first clone, a refresh and a delivery move.
func (c *Cache) trackedHead(ctx context.Context, p, branch string) (gitport.Ref, error) {
	head, err := c.resolve(ctx, p, "", trackingName(branch))
	if err == nil && head.CommitSHA == "" {
		err = refuse("branch commit")
	}
	head.Name = branch
	return head, err
}

// trackingPrefix holds the last upstream value of every public ref.
const trackingPrefix = "refs/oberth/upstream/"

// trackingName is the ref that holds public ref name's last upstream value.
func trackingName(name string) string {
	return trackingPrefix + strings.TrimPrefix(name, "refs/")
}

// reaches reports whether commit is in the cache and reachable from head.
func (c *Cache) reaches(ctx context.Context, p, commit, head string) (bool, error) {
	if err := c.commit(ctx, p, commit); isAbsent(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return c.ancestor(ctx, p, commit, head)
}

func (c *Cache) producer(ctx context.Context, repo string) (Remote, error) {
	if c.config.Upstream == nil {
		return Remote{}, nil
	}
	r, err := c.config.Upstream(ctx, repo)
	if err != nil {
		return Remote{}, unavailable("read producer registration", err)
	}
	if r.RepositoryID == 0 {
		return Remote{}, nil
	}
	if r.RepositoryID < 0 {
		return Remote{}, refuse("producer registration")
	}
	r.repository = repo
	r, err = validateRemote(r)
	if err != nil {
		return r, err
	}
	return r, nil
}

func (c *Cache) ancestor(ctx context.Context, p, commit, head string) (bool, error) {
	err := c.run(ctx, command{dir: p, args: []string{"merge-base", "--is-ancestor", commit, head}})
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}
