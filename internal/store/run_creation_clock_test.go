package store

import (
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
	"time"
)

func TestReviewCreationWindowWithNativeClockSkew(t *testing.T) {
	for _, skew := range []time.Duration{-2 * time.Second, 2 * time.Second} {
		t.Run(skew.String(), func(t *testing.T) {
			s := testStore(t)
			r, _ := accepted(t, s, "skewed-clock-run")
			nativeStart := r.CreatedAt.Add(skew)
			requireOK(t, s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepRunning, StartedAt: &nativeStart}}}))
			stored, err := s.Run(t.Context(), r.ID)
			requireOK(t, err)
			since := r.CreatedAt.Add(-time.Second)
			t.Logf("accepted created=%s native started=%s since=%s", stored.CreatedAt.Format(time.RFC3339Nano), stored.StartedAt.Format(time.RFC3339Nano), since.Format(time.RFC3339Nano))
			f := stateport.RunFilter{Since: since, Until: new(r.CreatedAt.Add(time.Second)), Limit: 100, Repositories: []string{r.Repo}}
			rows, err := s.Runs(t.Context(), f)
			requireOK(t, err)
			groups, err := s.RunCountGroups(t.Context(), f)
			requireOK(t, err)
			t.Logf("rows=%d groups=%v", len(rows), groups)
			if len(rows) != 1 || len(groups) != 1 || groups[0].Count != 1 {
				t.Fatal("run created after since omitted when native start precedes creation")
			}
		})
	}
}
