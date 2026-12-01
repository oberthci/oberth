package gitcache

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

// Pin reads producer identity and fresh ancestry; it creates no retention refs.
// ReceiveSource uses the same read in quarantine without importing pushed data.
func (c *Cache) Pin(ctx context.Context, at sourcecontract.Revision) (int64, bool, error) {
	id, _, reachable, err := c.defaultAncestor(ctx, at)
	return id, reachable, err
}

// DefaultAncestor requires a live forge head for release admission. It never
// uses cached refs or saved admission answers to authorize a release.
func (c *Cache) DefaultAncestor(ctx context.Context, at sourcecontract.Revision) (sourcecontract.Ref, bool, error) {
	return c.defaultProof(ctx, at, "")
}

// defaultAncestor consumes ordered producer evidence, checking it again
// after ancestry. Only an unanswered read permits a trusted tracking proof.
func (c *Cache) defaultAncestor(ctx context.Context, at sourcecontract.Revision) (int64, sourcecontract.Ref, bool, error) {
	r, p, err := c.pinProducer(ctx, at)
	if err != nil || r.RepositoryID == 0 {
		return 0, sourcecontract.Ref{}, false, err
	}
	result, late := c.admissionProof(ctx, p, r, c.pinHeadWait(ctx, p, r, at.Commit))
	if isAbsent(result.err) {
		return r.RepositoryID, sourcecontract.Ref{}, false, nil
	}
	if result.err != nil {
		return r.RepositoryID, sourcecontract.Ref{}, false, result.err
	}
	reachable, err := c.proofAncestor(ctx, r, at.Commit, result)
	if err == nil && !reachable && (result.cached || late != nil) {
		err = forgeRefusal(reasonForgeSilent, remedyForgeSilent, at.Repository, late)
	}
	return r.RepositoryID, result.head, reachable, err
}

// pinHeadWait uses the short wait only when an eligible local head already
// reaches the pin. Without an eligible local proof, the pin needs the full
// forge exchange. This chooses a wait, never an admission decision:
// an answered forge and the trust checks after waiting still decide.
func (c *Cache) pinHeadWait(ctx context.Context, p string, r Remote, commit string) time.Duration {
	result := c.currentEvidence(ctx, p, r)
	if result.err == nil && result.proof.store != "" {
		if reachable, err := c.reaches(ctx, p, commit, result.head.CommitSHA); err == nil && reachable {
			return c.budgets.headWait
		}
	}
	c.answers.mu.Lock()
	unloaded := c.answers.stores[p] == nil
	c.answers.mu.Unlock()
	if unloaded && result.err == nil && c.trustedCache(p, r) {
		if _, reachable := c.heldAncestor(ctx, p, r.DefaultBranch, commit); reachable {
			return c.budgets.headWait
		}
	}
	return c.budgets.refreshWait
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
	if err := c.ancestryCommit(ctx, p, commit, head); isAbsent(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	// A verified commit is its own ancestor. Keep the object/type check above:
	// equality alone cannot establish that either name is a local commit.
	if commit == head {
		if err := ctx.Err(); err != nil {
			return false, context.Cause(ctx)
		}
		return true, nil
	}
	return c.ancestor(ctx, p, commit, head)
}

// Equality avoids merge-base only after native parsing confirms that the named
// object itself is a commit, including its body. The second batch expression
// parses the commit; checking its returned name also refuses a peeled tag.
func (c *Cache) ancestryCommit(ctx context.Context, p, commit, head string) error {
	if commit != head {
		return c.commit(ctx, p, commit)
	}
	data, err := c.capture(ctx, command{dir: p,
		args:  []string{"cat-file", "--batch-check=%(objectname) %(objecttype)"},
		input: strings.NewReader(commit + "\n" + commit + "^{commit}\n")}, 256)
	if err != nil {
		return err
	}
	first, _, _ := strings.Cut(string(data), "\n")
	if first == commit+" missing" {
		return &gitport.AbsentError{Ref: commit}
	}
	want := commit + " commit"
	if string(data) != want+"\n"+want {
		return refuse("commit type")
	}
	return nil
}

func (c *Cache) producer(ctx context.Context, repo string) (Remote, error) {
	if c.config.Upstream == nil {
		return Remote{}, nil
	}
	r, err := c.lookupRegistration(ctx, repo)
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
	r.producerLookup = true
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
