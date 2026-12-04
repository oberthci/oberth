package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueDeliveryLargePromotionGraph(t *testing.T) {
	for _, size := range []struct{ chain, branches int }{{200, 50}, {400, 50}, {800, 10}} {
		t.Run(fmt.Sprintf("%d/%d", size.chain, size.branches), func(t *testing.T) {
			s := testStore(t)
			repo := atomicRepository(t, s)
			wanted := make([]stateport.IssueBranch, size.branches)
			for i := range size.chain {
				p := model.Promotion{ID: fmt.Sprint("p", i), Repo: repo.Canonical, SourceRef: fmt.Sprint("refs/heads/topic", i), TargetRef: "refs/heads/main", BaseSHA: fmt.Sprint("sha", i), ResultSHA: fmt.Sprint("sha", i+1), Status: model.PromotionPassed}
				seedIssuePromotion(t, s, p)
				if i < size.branches {
					wanted[i] = stateport.IssueBranch{Repo: repo.Canonical, Ref: p.SourceRef}
					seedIssuePublication(t, s, model.Publication{ID: fmt.Sprint("land", i), Repo: repo.Canonical, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
				}
			}
			seedIssuePublication(t, s, model.Publication{ID: "release", Repo: repo.Canonical, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{CommitSHA: fmt.Sprint("sha", size.chain)}})
			start := time.Now() //nolint:forbidigo // Measure the real delivery latency regression.
			got, err := s.IssueDeliveries(t.Context(), wanted)
			elapsed := time.Since(start) //nolint:forbidigo // The performance bound is wall-clock time.
			requireOK(t, err)
			for _, b := range wanted {
				if got[b] != "released" {
					t.Fatal(b, got[b])
				}
			}
			t.Logf("%d promotions / %d branches: %s", size.chain, size.branches, elapsed)
			if elapsed >= 500*time.Millisecond {
				t.Fatalf("delivery exceeded 500ms: %s", elapsed)
			}
		})
	}
}
