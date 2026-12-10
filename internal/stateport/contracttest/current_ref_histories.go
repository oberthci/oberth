package contracttest

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func checkCurrentRefHistories(t *testing.T, f RunFixture) {
	for _, c := range []struct {
		name     string
		statuses []stepmodel.RunStatus
	}{
		{"fixed-then-failed", []stepmodel.RunStatus{stepmodel.RunFailed, stepmodel.RunPassed, stepmodel.RunFailed}},
		{"retry-chain", []stepmodel.RunStatus{stepmodel.RunFailed, stepmodel.RunFailed, stepmodel.RunPassed}},
		{"running-after-failure", []stepmodel.RunStatus{stepmodel.RunFailed, stepmodel.RunRunning}},
	} {
		var latest stateport.Run
		for i, status := range c.statuses {
			latest = acceptOneRun(t, f, RunCase{ID: fmt.Sprintf("%s-%d", c.name, i), Ref: "refs/heads/" + c.name})
			if status == stepmodel.RunRunning {
				steps, err := f.Port.Steps(t.Context(), latest.ID)
				mustRun(t, err)
				steps[0].Status = stepmodel.StepRunning
				mustRun(t, f.Port.SaveProgress(t.Context(), latest.ID, stateport.Progress{Steps: steps}))
			} else {
				mustRun(t, f.Port.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: latest.ID, Revision: latest.Revision, Status: status}))
			}
		}
		q := stateport.RunFilter{CurrentRefs: true, Latest: true, Ref: latest.Ref, Limit: 100}
		rows, err := f.Port.Runs(t.Context(), q)
		mustRun(t, err)
		if len(rows) != 1 || rows[0].ID != latest.ID || rows[0].Status != c.statuses[len(c.statuses)-1] {
			t.Fatal("latest history changed", c.name, rows)
		}
		q.Status = stepmodel.RunFailed
		rows, err = f.Port.Runs(t.Context(), q)
		mustRun(t, err)
		groups, err := f.Port.RunCountGroups(t.Context(), q)
		mustRun(t, err)
		want := 0
		if c.name == "fixed-then-failed" {
			want = 1
		}
		count := 0
		for _, group := range groups {
			count += group.Count
		}
		if len(rows) != want || count != want {
			t.Fatal("past failure resurrected", c.name, rows, groups)
		}
	}
}
