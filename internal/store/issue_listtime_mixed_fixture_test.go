package store

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"os"
	"sort"
	"testing"
	"time"
)

func listTimeMixedStore(t *testing.T) *Store {
	t.Helper()
	s := listTimeStore(t)
	_, err := s.writer.ExecContext(t.Context(), `DELETE FROM issue_leases WHERE issue_id%7=0;
 UPDATE issues SET priority='backlog',value=json_set(value,'$.priority','backlog') WHERE state='open' AND id%19=0`)
	requireOK(t, err)
	merged := deliveryRun(t, s, issueDeliveryRun{"invented-merged", "invented-commit", stepmodel.RunPassed})
	seedIssuePromotion(t, s, model.Promotion{ID: "invented-promotion", Repo: merged.Repo, SourceRunID: merged.ID, SourceRef: merged.Ref, SourceSHA: *merged.CommitSHA, TargetRef: "refs/heads/main", ResultSHA: "invented-result", Status: model.PromotionPassed})
	seedIssuePublication(t, s, model.Publication{ID: "invented-publication", Repo: merged.Repo, PromotionID: "invented-promotion", Ref: "refs/heads/main", ObjectSHA: "invented-result", CommitSHA: new("invented-result"), Status: model.PublicationDelivered})
	_, err = s.writer.ExecContext(t.Context(), `UPDATE issues SET revision=revision+1,value=json_set(value,'$.branch','refs/heads/topic') WHERE state='open' AND repo=? AND id%11=0`, merged.Repo)
	requireOK(t, err)
	live, _ := accepted(t, s, "invented-live")
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET ref='refs/heads/invented-live',origin=json_set(origin,'$.trigger','branch') WHERE id=?`, live.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE issues SET revision=revision+1,value=json_set(value,'$.branch','refs/heads/invented-live') WHERE state='open' AND repo=? AND id%13=0`, live.Repo)
	requireOK(t, err)
	return s
}

// Record real adapter cost without a wall-time assertion on shared hosts.
func TestListTimeMixedMeasurements(t *testing.T) {
	if os.Getenv("LISTPAGE_TIMING") == "" {
		t.Skip("opt-in mixed issue list measurement")
	}
	s := listTimeMixedStore(t)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	for _, view := range []string{"in-progress", "backlog"} {
		f := model.IssueFilter{View: view, Limit: 50}
		samples := []time.Duration{}
		total := 0
		for range 31 {
			started := time.Now() //nolint:forbidigo // Measure real adapter cost without a wall-time assertion.
			page, err := s.ScopedIssues(t.Context(), scope, f)
			requireOK(t, err)
			if len(page.Issues) == 0 {
				t.Fatal("empty derived workload", view)
			}
			total = page.Total
			samples = append(samples, time.Since(started)) //nolint:forbidigo // Record actual adapter cost, not the injected business clock.
		}
		sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
		t.Logf("%s: %d matching issues, median %s", view, total, samples[len(samples)/2])
	}
}
