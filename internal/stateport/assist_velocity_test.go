package stateport

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func velocityJSON(t *testing.T, c model.AssistStatsCounts) map[string]any {
	t.Helper()
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAssistVelocityFailureReasonsAreDisjoint(t *testing.T) {
	f := savedStatsEvidence()
	f.Cycles = nil
	f.Audits = nil
	f.Nodes = nil
	f.Run.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "secret", HoldRefusal: "reads a secret"}, {Path: "secret", HoldRefusal: "reads a secret"}, {Path: "unfailed", HoldRefusal: "reads a secret"}}
	f.Run.Steps = []stepmodel.RunStep{{Path: "secret", Status: stepmodel.StepFailed}, {Path: "unknown", Status: stepmodel.StepFailed}}
	c, _ := aggregateStats(t, []AssistStatsRun{f})
	j := velocityJSON(t, c)
	if j["failed_steps"] != float64(2) || c.HoldsNotOffered != 1 || len(c.Refusals) != 0 {
		t.Fatal("failures must count per step; admission exclusions are not refused actions", j)
	}
}

func TestAssistVelocityPickupRequiresReceipt(t *testing.T) {
	f := savedStatsEvidence()
	f.Audits[0].Cycle.Operation = "reserve"
	c, _ := aggregateStats(t, []AssistStatsRun{f})
	if c.HoldsPickedUp != 0 {
		t.Fatal("reserve cycle is not a successful server pickup", c)
	}
	f.Audits[0].Cycle.Operation = "pickup"
	f.Audits = append(f.Audits, f.Audits[0])
	c, _ = aggregateStats(t, []AssistStatsRun{f})
	if c.HoldsPickedUp != 1 {
		t.Fatal("pickup receipts must deduplicate", c)
	}
}

func TestAssistVelocityTerminalResumeAndRunMedian(t *testing.T) {
	f := savedStatsEvidence()
	f.Cycles = nil
	f.Audits = nil
	f.Nodes = nil
	f.Run.Origin.ResumedFrom = "prior"
	f.Run.Origin.ResumeUID = "native"
	f.Run.Steps = []stepmodel.RunStep{executedResumeStep(f.Run.StartedAt)}
	f.Run.FinishedAt = new(f.Run.StartedAt.Add(2 * time.Minute))
	baseline := f
	baseline.Run.ID = "baseline"
	baseline.Run.Origin = model.RunOrigin{}
	baseline.Run.FinishedAt = new(baseline.Run.StartedAt.Add(10 * time.Minute))
	c, repos := aggregateStats(t, []AssistStatsRun{f, baseline})
	j := velocityJSON(t, c)
	if c.Resumes != 1 || c.ResumedPassedRuns != 1 || j["steps_continued"] != float64(1) || len(repos) != 1 || velocityJSON(t, repos[0].AssistStatsCounts)["median_run_minutes"] != float64(10) {
		t.Fatal("terminal continuation and unassisted run baseline missing", j, repos)
	}
}

func TestAssistVelocityRecordedOfferWinsAdmissionReason(t *testing.T) {
	f := savedStatsEvidence()
	f.Run.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "build", HoldRefusal: "reads a secret"}}
	c, _ := aggregateStats(t, []AssistStatsRun{f})
	if c.HoldsOffered != 1 || c.HoldsNotOffered != 0 || len(c.Refusals) != 0 {
		t.Fatal("one failed step cannot be both offered and not offered", c)
	}
}

func TestAssistVelocityRefusedResumeIsNotContinuation(t *testing.T) {
	f := savedStatsEvidence()
	f.Audits[0].RefusalReason = "hold changed"
	c, _ := aggregateStats(t, []AssistStatsRun{f})
	j := velocityJSON(t, c)
	if c.Resumes != 0 || c.ResumedPassedRuns != 0 || j["steps_continued"] != float64(0) || len(c.Refusals) != 1 {
		t.Fatal("a refused action is not a continuation", j)
	}
}

func TestAssistVelocityOtherReasonRetainedOnce(t *testing.T) {
	f := savedStatsEvidence()
	f.Cycles[0].Outcome = "abandoned"
	f.Audits[0].Cycle.Operation = "abandon"
	f.Audits[0].Category = "other"
	f.Audits[0].Reason = "source change"
	ack := f.Audits[0]
	ack.Cycle = new(*ack.Cycle)
	ack.Cycle.Operation = "abandon_ack"
	f.Audits = append(f.Audits, f.Audits[0], ack)
	c, _ := aggregateStats(t, []AssistStatsRun{f})
	if len(c.AbandonReasons) != 1 || c.AbandonReasons[0] != (model.AssistReasonCount{Reason: "other: source change", Count: 1}) {
		t.Fatal("other must retain the recorded explanation", c)
	}
}

func TestAssistVelocityLiveTriesAndTerminalPass(t *testing.T) {
	f := savedStatsEvidence()
	f.Run.Origin.ResumedFrom = "prior"
	f.Run.Origin.ResumeUID = "native"
	f.Run.Steps = []stepmodel.RunStep{executedResumeStep(f.Run.StartedAt)}
	first := f.Cycles[0]
	first.Generation = 2
	first.Outcome = "failed"
	audit := f.Audits[0]
	change := *audit.Cycle
	change.Generation = 2
	audit.Cycle = &change
	f.Cycles = append(f.Cycles, first)
	f.Audits = append(f.Audits, audit, audit)
	c, _ := aggregateStats(t, []AssistStatsRun{f})
	j := velocityJSON(t, c)
	if c.Resumes != 3 || c.ResumedPassedRuns != 1 || c.ResumedFailedRuns != 0 || j["steps_continued"] != float64(3) || c.SuccessfulContinuations != 2 {
		t.Fatal("count each continuation and fix try, a fixed run once", j)
	}
}

func TestAssistVelocityHistoricalHoldSuppressesNotOffered(t *testing.T) {
	f := savedStatsEvidence()
	f.Run.Assistance.Steps = []string{"build"}
	f.Cycles = nil
	f.Audits = nil
	f.Run.Steps = []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}}
	f.Run.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "build", HoldRefusal: "reads a secret"}}
	c, _ := aggregateStats(t, []AssistStatsRun{f})
	if c.HoldsNotOffered != 0 || c.FailedStepsWithoutRecordedHold != 1 {
		t.Fatal("historical hold evidence cannot become a not-offered failure", c)
	}
}

func TestAssistVelocityContinuationEvidence(t *testing.T) {
	for _, outcome := range []string{"passed", "failed", "", "open", "unknown", "lost", "expired", "abandoned", "canceled"} {
		for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed} {
			f := savedStatsEvidence()
			f.Cycles[0].Outcome = outcome
			f.Run.Status = status
			c, _ := aggregateStats(t, []AssistStatsRun{f})
			j := velocityJSON(t, c)
			want := 0
			if outcome == "passed" || outcome == "failed" || status == stepmodel.RunPassed && (outcome == "" || outcome == "open" || outcome == "unknown" || outcome == "lost") {
				want = 1
			}
			if j["steps_continued"] != float64(want) {
				t.Fatalf("outcome=%q status=%s: %v", outcome, status, j)
			}
		}
	}
}

func executedResumeStep(at *time.Time) stepmodel.RunStep {
	return stepmodel.RunStep{Path: "build", Status: stepmodel.StepPassed, StartedAt: at,
		Timing: &stepmodel.NativeTiming{WorkflowUID: "native", Attempts: []stepmodel.NativeAttemptTiming{{Containers: []stepmodel.NativeContainerTiming{{Name: "main", Started: at}}}}}}
}

func TestAssistVelocityTerminalResumeRequiresExecution(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                  string
		status                stepmodel.RunStatus
		step                  stepmodel.StepStatus
		node, container       *time.Time
		foreign, inconsistent bool
		want                  int
	}{
		{name: "accepted", status: stepmodel.RunQueued, step: stepmodel.StepPending},
		{name: "failed-before-start", status: stepmodel.RunFailed, step: stepmodel.StepFailed, node: new(at)},
		{name: "cancelled-before-start", status: stepmodel.RunCancelled, step: stepmodel.StepPending},
		{name: "ownership-only", status: stepmodel.RunRunning, step: stepmodel.StepQueued},
		{name: "carried-pass", status: stepmodel.RunRunning, step: stepmodel.StepPassed, node: new(at.Add(-time.Hour)), container: new(at.Add(-time.Hour))},
		{name: "waiting-with-timestamp", status: stepmodel.RunQueued, step: stepmodel.StepQueued, node: new(at)},
		{name: "running-without-container", status: stepmodel.RunRunning, step: stepmodel.StepRunning, node: new(at)},
		{name: "running", status: stepmodel.RunRunning, step: stepmodel.StepRunning, node: new(at), container: new(at), want: 1},
		{name: "failed-after-start", status: stepmodel.RunFailed, step: stepmodel.StepFailed, node: new(at), container: new(at.Add(time.Minute)), want: 1},
		{name: "cancelled-after-start", status: stepmodel.RunCancelled, step: stepmodel.StepRunning, node: new(at), container: new(at.Add(time.Minute)), want: 1},
		{name: "passed", status: stepmodel.RunPassed, step: stepmodel.StepPassed, node: new(at), container: new(at.Add(time.Minute)), want: 1},
		{name: "foreign-workflow", status: stepmodel.RunPassed, step: stepmodel.StepPassed, node: new(at), container: new(at), foreign: true},
		{name: "inconsistent-clock", status: stepmodel.RunPassed, step: stepmodel.StepPassed, node: new(at), container: new(at), inconsistent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := executedResumeStep(tc.container)
			step.Status, step.StartedAt = tc.step, tc.node
			step.Timing.Attempts[0].ControllerStarted = tc.node
			step.Timing.Attempts[0].Containers[0].Inconsistent = tc.inconsistent
			if tc.foreign {
				step.Timing.WorkflowUID = "other"
			}
			f := AssistStatsRun{Run: Run{RunSummary: stepmodel.RunSummary{ID: "successor", Repo: "origin/team/repo", CreatedAt: at, Status: tc.status, StartedAt: new(at.Add(-time.Hour)), Steps: []stepmodel.RunStep{step}}, Origin: model.RunOrigin{ResumedFrom: "prior", ResumeUID: "native"}}}
			c, repos := aggregateStats(t, []AssistStatsRun{f})
			if c.Resumes != 1 || c.StepsContinued != tc.want || len(repos) != 1 || repos[0].StepsContinued != tc.want {
				t.Fatalf("intent remains counted; only observed execution avoids a rerun: %+v %+v", c, repos)
			}
		})
	}
}
