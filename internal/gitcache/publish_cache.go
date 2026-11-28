package gitcache

import (
	"context"
	"path/filepath"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (c *Cache) publishCached(ctx context.Context, p string, remote Remote, r *model.Publication) error {
	if err := c.publishIntent(ctx, p, remote, r); err != nil {
		return err
	}
	if c.evidenceReady != nil {
		c.evidenceReady("publication")
	}
	slot := c.repositoryGate(p + "/fetch")
	if err := acquireContext(ctx, slot); err != nil {
		return err
	}
	defer func() { <-slot }()
	return c.recordPublication(ctx, p, remote, *r)
}

type publicationCommit struct {
	record   model.Publication
	remote   Remote
	updates  []RefUpdate
	proof    evidence
	snapshot outcome
}

// Confirmed publication shares the repository fence with refresh and
// registration. Its native work cannot block readers of completed evidence.
func (c *Cache) recordPublication(ctx context.Context, p string, remote Remote, r model.Publication) error {
	if err := c.lock(ctx, p); err != nil {
		return err
	}
	defer c.unlock(p)
	public, err := c.refInventory(ctx, p)
	if err != nil {
		return err
	}
	var updates []RefUpdate
	if public[r.Ref] == r.ObjectSHA || public[r.Ref] == *r.PreviousSHA {
		if public[r.Ref] != r.ObjectSHA && receivePending(p) {
			pending := publicerr.New(publicerr.Unavailable, reasonPending, remedyPending, nil)
			pending.ID = gitport.ReceivePendingID
			return pending
		}
		updates = []RefUpdate{{Ref: r.Ref, OldSHA: public[r.Ref], NewSHA: r.ObjectSHA}}
	}
	c.answers.mu.Lock()
	commit, err := c.preparePublication(ctx, p, publicationCommit{record: r, remote: remote, updates: updates})
	c.answers.mu.Unlock()
	if err != nil {
		return err
	}
	return c.commitPublication(ctx, p, commit)
}

func (c *Cache) preparePublication(ctx context.Context, p string, commit publicationCommit) (publicationCommit, error) {
	if err := c.matchRegistration(ctx, commit.remote); err != nil {
		return commit, err
	}
	s := c.evidenceState(ctx, p, commit.remote)
	commit.snapshot = s.snapshot
	s.invalidate()
	commit.proof = s.token(p)
	return commit, nil
}

func (c *Cache) commitPublication(ctx context.Context, p string, commit publicationCommit) error {
	r := commit.record
	stamp, identity := readRecord(filepath.Join(p, "oberth-refreshed"))
	if err := writeDurable(filepath.Join(p, "oberth-refreshed"), nil); err != nil {
		return err
	}
	if err := markReconciliation(p, commit.updates); err != nil {
		return err
	}
	native := append([]RefUpdate{{Ref: trackingName(r.Ref), NewSHA: r.ObjectSHA}}, commit.updates...)
	if err := c.refTransaction(ctx, p, native); err != nil {
		return err
	}
	if err := writeDurable(filepath.Join(p, "oberth-refreshed"), []byte(stamp.Format(time.RFC3339Nano)+"\n"+identity)); err != nil {
		return err
	}
	if err := clearReconciliation(p); err != nil {
		return err
	}
	c.answers.mu.Lock()
	defer c.answers.mu.Unlock()
	if identity != forgeIdentity(commit.remote) {
		return nil
	}
	head := commit.snapshot.head
	if r.Ref == commit.remote.DefaultBranch {
		head = gitport.Ref{Name: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: r.ObjectSHA}
	}
	if head.ObjectSHA != "" {
		proof := commit.proof
		proof.at = stamp
		c.answers.stores[p].snapshot = outcome{head: head, proof: proof, cached: true}
	}
	return nil
}
