package model

import (
	"fmt"
	"testing"
)

func TestBatchReleaseRepeatedResultsBoundSeedStorage(t *testing.T) {
	for _, count := range []int{500, 5000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			promotions := make([]Promotion, count)
			for i := range promotions {
				promotions[i] = Promotion{
					ID: fmt.Sprint(i), Repo: "repo", TargetRef: "main", Status: PromotionPassed,
					ResultSHA: "result", SourceSHA: "result", BaseSHA: "base",
					IssueIDs: []int64{1}, IssueCommits: map[int64][]string{1: {"fix"}},
					RevertedCommits: []string{"other"},
				}
			}
			heads := make([]issueDeliveryCommit, count/10)
			for i := range heads {
				heads[i] = issueDeliveryCommit{"repo", "result"}
			}
			_, parents := promotionHistoryGraph(promotions)
			x := newPromotionReleaseIndex(promotions, parents, heads)
			// Two distinct commits need two packed sets, regardless of how many
			// promotions or duplicate parent edges name those commits.
			limit := 2 * ((len(heads) + count + 63) / 64)
			if x.work.seedWords > limit {
				t.Fatalf("seed storage uses %d words for two commits; limit %d", x.work.seedWords, limit)
			}
			if len(x.issues(-1)) != count {
				t.Fatal("repeated promotions lost release evidence")
			}
			t.Logf("%d promotions, %d releases: %d seed words", count, len(heads), x.work.seedWords)
		})
	}
}
