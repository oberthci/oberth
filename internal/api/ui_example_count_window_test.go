package api_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestExampleCountWindowIncludesCompleteTotal(t *testing.T) {
	day := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	runs := []apicontract.RunRecord{
		{RunSummary: stepmodel.RunSummary{Repo: "origin/team/api", Status: stepmodel.RunQueued, CreatedAt: day}},
		{RunSummary: stepmodel.RunSummary{Repo: "origin/team/web", Status: stepmodel.RunFailed, CreatedAt: day.Add(time.Nanosecond), StartedAt: new(day.Add(-time.Hour))}},
		{RunSummary: stepmodel.RunSummary{Repo: "origin/team/api", Status: stepmodel.RunFailed, CreatedAt: day.Add(24 * time.Hour)}},
		{RunSummary: stepmodel.RunSummary{Repo: "origin/team/api", Status: stepmodel.RunPassed, CreatedAt: day.Add(-time.Nanosecond)}},
	}
	q := apicontract.UpstreamViewArgs{Since: day.Format(time.RFC3339Nano), Until: day.Add(24 * time.Hour).Format(time.RFC3339Nano), ByRepo: true}
	got := exampleCounts(runs, q)
	if got.Total == nil || *got.Total != 2 || got.Queued != 1 || got.Failed != 1 {
		t.Fatal(got)
	}
	if got.Repositories == nil || len(*got.Repositories) != 2 {
		t.Fatal(got)
	}
	q.Upstreams = new("")
	got = exampleCounts(runs, q)
	if got.Total == nil || *got.Total != 0 {
		t.Fatal(got)
	}
}
