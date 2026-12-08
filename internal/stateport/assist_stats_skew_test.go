package stateport

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func activityStatsRun(id, repo string, activity [3]int) AssistStatsRun {
	execs, holds, resumes := activity[0], activity[1], activity[2]
	f := savedStatsEvidence()
	f.Run.ID, f.Run.Repo = id, repo
	f.Cycles, f.Nodes, f.Audits = nil, nil, nil
	for i := range holds {
		f.Cycles = append(f.Cycles, model.AssistCycle{NodeID: fmt.Sprint(i), PodUID: "pod", NativeUID: "native", Generation: 1})
	}
	for _, op := range []struct {
		name string
		n    int
	}{{"exec", execs}, {"resume", resumes}} {
		for i := range op.n {
			f.Audits = append(f.Audits, AssistStatsAudit{HoldAudit: HoldAudit{NodeID: fmt.Sprint(i), PodUID: "pod", Cycle: &AssistCycleChange{Operation: op.name, NativeUID: "native", Generation: 1}}})
		}
	}
	return f
}

func TestAssistStatsSkewMediansAndTopRuns(t *testing.T) {
	facts := []AssistStatsRun{
		activityStatsRun("large-exec", "origin/team/a", [3]int{10, 0, 0}),
		activityStatsRun("large-hold", "origin/team/b", [3]int{0, 9, 3}),
		activityStatsRun("small", "origin/team/a", [3]int{2, 1, 1}),
		activityStatsRun("zero", "origin/team/b", [3]int{0, 0, 0}),
	}
	c, repos := aggregateStats(t, facts)
	if !reflect.DeepEqual([]any{c.RunCount, c.ExecSessions, c.HoldsOffered, c.Resumes, c.SkewNote}, []any{4, 12, 10, 4, "one run exceeds 25% of activity"}) {
		t.Fatal("cohort or skew missing", c)
	}

	for _, median := range []struct {
		got  *float64
		want float64
	}{{c.MedianExecSessionsPerRun, 1}, {c.MedianHoldsOfferedPerRun, .5}, {c.MedianResumesPerRun, .5}} {
		if median.got == nil || *median.got != median.want {
			t.Fatal("zero-inclusive median", c)
		}
	}
	wantExec := []model.AssistRunContribution{{ID: "large-exec", Repo: "origin/team/a", Count: 10, SharePercent: 100.0 * 10 / 12}, {ID: "small", Repo: "origin/team/a", Count: 2, SharePercent: 100.0 * 2 / 12}}
	wantHold := []model.AssistRunContribution{{ID: "large-hold", Repo: "origin/team/b", Count: 9, SharePercent: 90}, {ID: "small", Repo: "origin/team/a", Count: 1, SharePercent: 10}}
	if !reflect.DeepEqual(c.TopExecRuns, wantExec) || !reflect.DeepEqual(c.TopHoldRuns, wantHold) {
		t.Fatal("rankings or shares missing", c)
	}
	assertStatsRepoActivity(t, repos)

	slices.Reverse(facts)
	var a AssistStatsAccumulator
	for _, f := range facts {
		if _, err := a.Add(t.Context(), []AssistStatsRun{f}); err != nil {
			t.Fatal(err)
		}
	}
	got, gotRepos := a.Result()
	if !reflect.DeepEqual(c, got) || !reflect.DeepEqual(repos, gotRepos) {
		t.Fatal("page/order-dependent summary", got)
	}
}

func TestAssistStatsSkewThresholdAndEmpty(t *testing.T) {
	for _, metric := range []string{"exec", "holds", "resumes"} {
		t.Run(metric, func(t *testing.T) {
			var facts []AssistStatsRun
			for i := range 4 {
				e, h, r := 0, 0, 0
				switch metric {
				case "exec":
					e = 1
				case "holds":
					h = 1
				case "resumes":
					r = 1
				}
				facts = append(facts, activityStatsRun(fmt.Sprint(i), "origin/team/a", [3]int{e, h, r}))
			}
			c, _ := aggregateStats(t, facts)
			if c.SkewNote != "" {
				t.Fatal("exactly 25% is not skew", c)
			}
			c, _ = aggregateStats(t, facts[:3])
			if c.SkewNote == "" || len(c.SkewNote) > 40 {
				t.Fatal("over 25% must be labeled within reason budget", c)
			}
		})
	}
}

func TestAssistStatsEmptyActivity(t *testing.T) {
	c, _ := aggregateStats(t, nil)
	if c.RunCount != 0 || c.SkewNote != "" || c.MedianExecSessionsPerRun != nil || c.MedianHoldsOfferedPerRun != nil || c.MedianResumesPerRun != nil || len(c.TopExecRuns) != 0 || len(c.TopHoldRuns) != 0 {
		t.Fatal("invented empty activity", c)
	}
}

func TestAssistStatsTopRunsBoundAndTies(t *testing.T) {
	var facts []AssistStatsRun
	for i := 9; i >= 0; i-- {
		facts = append(facts, activityStatsRun(fmt.Sprint(i), "origin/team/a", [3]int{1, 1, 0}))
	}
	c, _ := aggregateStats(t, facts)
	if len(c.TopExecRuns) != 5 || len(c.TopHoldRuns) != 5 {
		t.Fatal("top lists must be bounded", c)
	}
	for i := range 5 {
		if c.TopExecRuns[i].ID != fmt.Sprint(i) || c.TopHoldRuns[i].ID != fmt.Sprint(i) || c.TopExecRuns[i].SharePercent != 10 {
			t.Fatal("unstable tie order/share", c)
		}
	}
	if c.SkewNote != "" {
		t.Fatal("balanced cohort labeled skewed", c)
	}
}

func TestAssistStatsActivityResultDoesNotChangeAfterAdd(t *testing.T) {
	var a AssistStatsAccumulator
	if _, err := a.Add(t.Context(), []AssistStatsRun{activityStatsRun("first", "origin/team/b", [3]int{1, 1, 1})}); err != nil {
		t.Fatal(err)
	}
	before, repos := a.Result()
	if _, err := a.Add(t.Context(), []AssistStatsRun{activityStatsRun("second", "origin/team/a", [3]int{1, 1, 1})}); err != nil {
		t.Fatal(err)
	}
	after, _ := a.Result()
	if before.RunCount != 1 || before.TopExecRuns[0].SharePercent != 100 || repos[0].TopHoldRuns[0].SharePercent != 100 || *before.MedianExecSessionsPerRun != 1 {
		t.Fatal("returned summary changed", before, repos)
	}
	if after.TopExecRuns[0].ID != "second" || after.TopHoldRuns[0].ID != "second" || after.TopExecRuns[0].SharePercent != 50 {
		t.Fatal("repository tie ordering or new shares", after)
	}
}

func assertStatsRepoActivity(t *testing.T, repos []model.AssistRepoStats) {
	t.Helper()
	if len(repos) != 2 {
		t.Fatal("repository summary", repos)
	}
	got := []any{repos[0].Repo, repos[0].RunCount, repos[0].MedianExecSessionsPerRun, repos[1].HoldsOffered, repos[1].MedianHoldsOfferedPerRun}
	want := []any{"origin/team/a", 2, new(6.0), 9, new(4.5)}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("repository medians", repos)
	}
	if len(repos[1].TopHoldRuns) != 1 || repos[1].TopHoldRuns[0].SharePercent != 100 {
		t.Fatal("repository shares", repos)
	}
}
