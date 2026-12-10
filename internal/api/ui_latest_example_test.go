package api_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestExampleLatestSelectsBeforeStatusAndTime(t *testing.T) {
	at := browserNow()
	makeRun := func(id, ref string, status stepmodel.RunStatus, created time.Time) apicontract.RunRecord {
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: id, Repo: "origin/team/api", Ref: ref, Status: status, CreatedAt: created}}
	}
	// Sequence order is newest first, even when the creation clock reversed.
	runs := []apicontract.RunRecord{
		makeRun("new-pass", "refs/heads/fix", stepmodel.RunPassed, at.Add(-48*time.Hour)),
		makeRun("tag", "refs/tags/v1", stepmodel.RunFailed, at.Add(-time.Hour)),
		makeRun("old-fail", "refs/heads/fix", stepmodel.RunFailed, at.Add(-time.Hour)),
	}
	got := exampleCounts(runs, apicontract.UpstreamViewArgs{Latest: true, ByRepo: true, Since: at.Add(-24 * time.Hour).Format(time.RFC3339Nano)})
	if got.Failed != 1 || got.Total == nil || *got.Total != 1 {
		t.Fatal("example counts selected an old failure", got)
	}
	call, err := exampleRunList(runs).Prepare(t.Context(), apicontract.Caller{}, apicontract.RunListArgs{Latest: true, Status: "failed", Since: at.Add(-24 * time.Hour).Format(time.RFC3339Nano)})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	if err != nil || len(page.Runs) != 1 || page.Runs[0].ID != "tag" {
		t.Fatal("example list selected an old failure or hid release", page, err)
	}
}
