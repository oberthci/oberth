package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestResumeFromStepDurableStats(t *testing.T) {
	s, r := statsFixture(t)
	now := testOptions().Clock()
	audit := stateport.AssistStatsAudit{At: now, HoldAudit: stateport.HoldAudit{NodeID: "new-test", PodUID: "new-pod", FromStep: "gen", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: r.Origin.NativeUID(), Generation: 1}}}
	statsAudit(t, s, r, audit)
	audit.At = now.Add(time.Second)
	audit.FromStep = "build"
	statsAudit(t, s, r, audit)
	out, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: now.Add(time.Hour), Repositories: []string{r.Repo}})
	requireOK(t, err)
	if out.Totals.Resumes != 4 || !reflect.DeepEqual(out.Totals.ResumesByFromStep, map[string]int{"gen": 1}) {
		t.Fatal(out.Totals)
	}
	if len(out.Repositories) != 1 || !reflect.DeepEqual(out.Repositories[0].ResumesByFromStep, out.Totals.ResumesByFromStep) {
		t.Fatal(out.Repositories)
	}
}
