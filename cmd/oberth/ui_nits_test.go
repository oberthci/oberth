package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUINitsCLI(t *testing.T) {
	b := patchStepDisplayBindings(t)
	for _, detail := range []bool{false, true} {
		t.Run(map[bool]string{false: "summary", true: "detail"}[detail], func(t *testing.T) {
			checkPatchStepCLI(t, b, detail)
		})
	}
	t.Run("stats", func(t *testing.T) { checkUINitsCLIStats(t, b) })
}

func checkPatchStepCLI(t *testing.T, b apicontract.Bindings, detail bool) {
	t.Helper()
	a, out, diag := fixture(t, b)
	args := []string{"run", "get", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	if detail {
		args = append(args, "--detail")
	}
	if a.run(t.Context(), args) != 0 {
		t.Fatal(diag.String())
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, "└ p2") && (!strings.Contains(line, "passed") || !strings.Contains(line, "fixed") || strings.Contains(line, "before patch")) {
			t.Fatal("step row contradicts its final outcome", line)
		}
	}
	if !strings.Contains(out.String(), "└ p2") || strings.Contains(out.String(), "Passed before patch.") != detail || detail && !strings.Contains(out.String(), "native detail restricted") {
		t.Fatal("parallel step or historical detail missing", out.String())
	}
}

func patchStepDisplayBindings(t *testing.T) apicontract.Bindings {
	t.Helper()
	now := fake.NewClock().Now
	db := statefake.NewRuns(now)
	db.SeedRepository(stateport.Repository{Canonical: "origin/team/repo", Upstream: "origin", Name: "team/repo"})
	db.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Repo: "origin/team/repo", Status: stepmodel.RunPassed, CreatedAt: now()},
		Origin:     model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}, Assisted: true, PassedBeforePatch: []string{"p2"}},
		Assistance: model.AssistHistory{Count: 1, StepCounts: map[string]int64{"p2": 1}, Cycles: []model.AssistCycle{{Sequence: 1, Step: "p2", Outcome: "passed"}}}})
	db.SeedSteps("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", []stepmodel.RunStep{{Path: "p1", Name: "p1", ParallelGroup: 1, Status: stepmodel.StepPassed}, {Path: "p2", Name: "p2", ParallelGroup: 1, Status: stepmodel.StepPassed, Detail: "native detail restricted"}})
	absent := collectedNativePorts{}
	svc, err := service.New(t.Context(), service.Config{Publications: db, Promotions: db, MovingGit: absent, HoldStore: db, Holds: absent, Runs: db, Catalog: db, Events: db, Git: absent, Source: absent, Exec: contracttest.ExecFuncs{}, Starter: absent, Logs: contracttest.LogsFuncs{UsageFunc: func(context.Context, stateport.Run) (logcontract.Usage, error) { return logcontract.Usage{}, nil }}, Authority: retainedReadAuthority{}, Now: now, NewID: func() string { return "unused" }, OnError: func(err error) { t.Error(err) }, AfterFunc: func(d time.Duration, f func()) service.Timer { return time.AfterFunc(d, f) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	return svc.Bindings()
}

func checkUINitsCLIStats(t *testing.T, b apicontract.Bindings) {
	t.Helper()
	runs := []model.AssistRunContribution{{ID: "first-run", Repo: "origin/team/repo", Count: 3, SharePercent: 75}, {ID: "second-run", Repo: "origin/team/repo", Count: 1, SharePercent: 25}}
	b.RunHoldStats.Handler = &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: apicontract.RunHoldStats{AssistStats: model.AssistStats{Totals: model.AssistStatsCounts{TopExecRuns: runs, TopHoldRuns: runs}}}}
	for _, detail := range []bool{false, true} {
		a, out, diag := fixture(t, b)
		args := []string{"run", "hold", "stats"}
		if detail {
			args = append(args, "--detail")
		}
		if a.run(t.Context(), args) != 0 {
			t.Fatal(diag.String())
		}
		for _, heading := range []string{"Top exec runs (up to 5):", "Top hold runs (up to 5):"} {
			if strings.Count(out.String(), heading) != 1 {
				t.Fatal("stats heading must appear once", out.String())
			}
		}
		for _, row := range []string{"first-run | origin/team/repo | 3 (75.0%)", "second-run | origin/team/repo | 1 (25.0%)"} {
			if strings.Count(out.String(), row+"\n") != 2 {
				t.Fatal("stats contribution did not stay on one line", out.String())
			}
		}
	}
}
