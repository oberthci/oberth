//go:build linux

package gitcache

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestPinWaitUsesDurableSnapshotOnlyBeforeEvidenceOwnerExists(t *testing.T) {
	for _, state := range []string{"unloaded", "invalidated", "resident"} {
		t.Run(state, func(t *testing.T) {
			x := newAncestryIdentityFixture(t)
			c := x.cache
			now := time.Unix(2000000000, 0)
			c.ctx, c.answers = t.Context(), newHeadAnswers()
			c.config.Now = func() time.Time { return now }
			r := Remote{RepositoryID: 1, URL: "/forge", DefaultBranch: "refs/heads/main", repository: "origin/team/producer", producerLookup: true}
			if err := c.run(t.Context(), command{dir: x.root, args: []string{"update-ref", trackingName(r.DefaultBranch), x.first}}); err != nil {
				t.Fatal(err)
			}
			if err := c.recordRefreshAt(x.root, r, now); err != nil {
				t.Fatal(err)
			}
			if state != "unloaded" {
				owner := &headState{identity: proofIdentity(r)}
				c.answers.stores[x.root] = owner
				if state == "resident" {
					proof := owner.token(x.root)
					proof.at = now
					owner.snapshot = outcome{cached: true, proof: proof, head: sourcecontract.Ref{Name: r.DefaultBranch, ObjectSHA: x.first, CommitSHA: x.first}}
				}
			}
			want := c.budgets.headWait
			if state == "invalidated" {
				want = c.budgets.refreshWait
			}
			if got := c.pinHeadWait(t.Context(), x.root, r, x.first); got != want {
				t.Fatalf("%s snapshot chose %s wait, want %s", state, got, want)
			}
		})
	}
}
