package gitcache

import (
	"context"
	"path/filepath"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
)

type snapshotImport struct {
	directory string
	refs      map[string]string
	proof     evidence
	observed  time.Time
}

type snapshotCommit struct {
	change mirrorChange
	proof  evidence
	kept   outcome
}

// The repository gate covers import. The generation owner reserves the next
// generation before disk work: old head tokens cannot commit, and new tokens
// cannot be captured until the gate reopens. Completed proof reads stay short.
func (c *Cache) importSnapshot(ctx context.Context, t fetchTarget, in snapshotImport) ([]RefUpdate, error) {
	before, err := c.tracking(ctx, t.store)
	if err != nil {
		return nil, err
	}
	if len(in.refs) == 0 {
		if err := lostForgeHistory(before); err != nil {
			return nil, err
		}
	}
	// The repository gate keeps registration writes out. Resolve physical
	// identity before taking the shared metadata lock, then fence its receipt
	// under that lock before reserving the import generation.
	if err := c.verifyUpstream(ctx, t.remote); err != nil {
		return nil, err
	}
	c.answers.mu.Lock()
	commit, err := c.prepareSnapshot(ctx, t, in)
	c.answers.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if err := c.importSnapshotObjects(ctx, t, in); err != nil {
		return nil, err
	}
	commit.change = mirrorChange{before: before, after: in.refs, repository: t.repo, defaultBranch: t.remote.DefaultBranch}
	return c.commitSnapshot(ctx, t, in, commit)
}

func (c *Cache) prepareSnapshot(ctx context.Context, t fetchTarget, in snapshotImport) (snapshotCommit, error) {
	s := c.answers.stores[t.store]
	if !c.registrationMatches(t.remote) {
		return snapshotCommit{}, superseded()
	}
	if s == nil || !s.matches(in.proof) {
		return snapshotCommit{}, superseded()
	}
	head := gitport.Ref{Name: t.remote.DefaultBranch, ObjectSHA: in.refs[t.remote.DefaultBranch], CommitSHA: in.refs[t.remote.DefaultBranch]}
	if s.serial != in.proof.serial && (s.answer.err != nil || !sameHead(s.answer.head, head)) {
		return snapshotCommit{}, superseded()
	}
	kept := s.answer
	s.invalidate()
	return snapshotCommit{proof: s.token(t.store), kept: kept}, nil
}

func (c *Cache) importSnapshotObjects(ctx context.Context, t fetchTarget, in snapshotImport) error {
	if len(in.refs) == 0 {
		return nil
	}
	args := []string{"fetch", "--no-auto-maintenance", "--no-write-fetch-head", "--no-tags", "--", in.directory}
	for _, oid := range in.refs {
		args = append(args, oid)
	}
	return c.run(ctx, command{dir: t.store, args: args})
}

func (c *Cache) commitSnapshot(ctx context.Context, t fetchTarget, in snapshotImport, commit snapshotCommit) ([]RefUpdate, error) {
	if err := removeDurable(filepath.Join(t.store, "oberth-refreshed")); err != nil {
		return nil, err
	}
	updates, err := c.mirror(ctx, t.store, commit.change)
	if err != nil {
		return nil, err
	}
	if c.evidenceReady != nil {
		c.evidenceReady("snapshot publication")
	}
	if err := c.recordRefreshAt(t.store, t.remote, in.observed); err != nil {
		return nil, err
	}
	if err := clearReconciliation(t.store); err != nil {
		return nil, err
	}
	c.answers.mu.Lock()
	defer c.answers.mu.Unlock()
	s := c.answers.stores[t.store]
	head := gitport.Ref{Name: t.remote.DefaultBranch, ObjectSHA: in.refs[t.remote.DefaultBranch], CommitSHA: in.refs[t.remote.DefaultBranch]}
	proof := commit.proof
	proof.at = in.observed
	s.snapshot = outcome{head: head, proof: proof, cached: true}
	kept := commit.kept
	if kept.err == nil && kept.proof.store != "" && sameHead(kept.head, head) {
		kept.proof.generation = proof.generation
		s.answer = kept
	}
	return updates, nil
}
