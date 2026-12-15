package service_test

import (
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestListFilterBundledViewCounts(t *testing.T) {
	f, live := currentFailureFixture(t)
	old := live.Clone()
	old.ID = "99999999999999999999999999999999"
	old.Ref = "refs/heads/old-passed"
	old.Status = stepmodel.RunPassed
	old.CreatedAt = live.CreatedAt.Add(-48 * time.Hour)
	f.store.native.SeedRun(old)
	for _, query := range []string{"", "live", "missing"} {
		var all apicontract.RunCounts
		readCurrentFailureView(t, f, "/api/runs/counts?by_repo=true&query="+url.QueryEscape(query), &all)
		want := map[string][]apicontract.RunRepositoryCounts{"passed": {}, "failed": {}, "held": {}}
		if query != "missing" {
			failures := 2
			if query == "live" {
				failures = 1
			}
			want["failed"] = []apicontract.RunRepositoryCounts{{Repo: repository, Counts: map[stepmodel.RunStatus]int{stepmodel.RunFailed: failures}}}
		}
		if query == "" {
			want["passed"] = []apicontract.RunRepositoryCounts{{Repo: repository, Counts: map[stepmodel.RunStatus]int{stepmodel.RunPassed: 1}}}
		}
		if all.Views == nil || !reflect.DeepEqual(*all.Views, want) {
			t.Fatalf("query %q bundled counts: got %+v want %+v", query, all.Views, want)
		}
	}
}
