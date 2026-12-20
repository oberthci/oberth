package store

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type unrecordedHoldCase struct {
	name, reason, want string
}

func TestAssistStatsUnrecordedHoldReasons(t *testing.T) {
	for _, tc := range []unrecordedHoldCase{
		{"armed", "exited with code 7", "armed hold not recorded"},
		{"historical", "step failed", "hold decision not recorded"},
		{"init", "init container failed", "before hold: init container failed"},
		{"source", "source delivery failed", "before hold: source delivery failed"},
		{"secret", "secret delivery failed", "before hold: secret delivery failed"},
		{"image", "image pull failed", "before hold: image pull failed"},
		{"scheduling", "waiting for a node", "before hold: waiting for a node"},
		{"quota", "quota exceeded", "before hold: quota exceeded"},
		{"pod", "Pod refused by the cluster", "before hold: Pod refused by the cluster"},
		{"startup", "failed before starting", "before hold: failed before starting"},
		{"cancelled", "stopped", "cancelled; hold not recorded"},
		{"held-cancelled", "stopped", "hold observed without cycle"},
		{"held-active", "held for a fix", "hold observed without cycle"},
		{"unavailable", "step failed", "hold report unavailable"},
		{"replacement", "step failed", "pod replaced; hold not recorded"},
		{"root", "step failed", "armed hold not recorded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkUnrecordedHoldCase(t, tc)
		})
	}
}

func assertUnrecordedStats(t *testing.T, s *Store, r stateport.Run, reason string) {
	t.Helper()
	head := independentHead(t, s.readers)
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour), Repositories: []string{r.Repo}})
	requireOK(t, err)
	raw, err := json.Marshal(got)
	requireOK(t, err)
	var fresh model.AssistStats
	requireOK(t, json.Unmarshal(raw, &fresh))
	c := fresh.Totals
	want := model.AssistStatsCounts{
		RunCount: 1, WindowRunCount: 2, MedianExecSessionsPerRun: new(0.0), MedianHoldsOfferedPerRun: new(0.0), MedianResumesPerRun: new(0.0), TopExecRuns: []model.AssistRunContribution{}, TopHoldRuns: []model.AssistRunContribution{},
		AssistedFailedRuns: 1, FailedSteps: 1, FailedStepsWithoutRecordedHold: 1,
		UnrecordedHoldReasons: []model.AssistReasonCount{{Reason: reason, Count: 1}},
		NotOpenedReasons:      []model.AssistReasonCount{},
		NotOfferedReasons:     []model.AssistReasonCount{}, Refusals: []model.AssistReasonCount{},
		ReleaseReasons: []model.AssistReasonCount{}, OutcomeCauses: []model.AssistReasonCount{}, ExpiredHoldReasons: []model.AssistReasonCount{}, Agents: []model.AssistAgentCount{},
	}
	if r.Origin.Resumed() {
		want.StepsContinued = 1
		want.Resumes = 1
		want.ResumedFailedRuns = 1
		want.MedianResumesPerRun = new(1.0)
		want.SkewNote = "one run exceeds 25% of activity"
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("unrecorded failure lost its reason or invented an offer: %s", raw)
	}
	if fresh.Partial || len(fresh.Repositories) != 1 || !reflect.DeepEqual(fresh.Repositories[0].AssistStatsCounts, c) || utf8.RuneCountInString(reason) > 40 || independentHead(t, s.readers) != head {
		t.Fatal("reason budget, cohort, repository totals or read-only contract", fresh)
	}
}

func unrecordedHoldFixture(t *testing.T, tc unrecordedHoldCase) (*Store, stateport.Run, string) {
	t.Helper()
	s, r := assistFixture(t)
	path := "build"
	if tc.name == "root" {
		path = ""
	}
	plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: path, HoldArmed: true}}}
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,'$.plan',json(?)) WHERE id=?`, encode(plan), r.ID)
	requireOK(t, err)
	step := stepmodel.RunStep{Path: path, Status: stepmodel.StepFailed, DisplayReason: tc.reason}
	if tc.name == "held-active" {
		step.Status = stepmodel.StepHeld
	}
	if tc.name == "unavailable" {
		step.Diagnostic = &stepmodel.NativeDiagnostic{HoldReportUnavailable: true}
	}
	requireOK(t, s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: []stepmodel.RunStep{step}}))
	if tc.name == "historical" {
		_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_remove(admission,'$.plan') WHERE id=?`, r.ID)
		requireOK(t, err)
	}
	if tc.name == "held-cancelled" {
		body, err := json.Marshal(model.HeldNotice{Step: path, HeldSince: s.options.Clock(), SecondsAfterOpen: 60})
		requireOK(t, err)
		_, err = eventForTest(t.Context(), s, stateport.EventWrite{Event: model.AgentEvent{Kind: string(model.EventRunHeld), RunID: r.ID, Repo: r.Repo, Data: body}, Dedupe: "held"})
		requireOK(t, err)
	}
	if tc.name == "replacement" {
		requireOK(t, putNodes(t, s, evidenceInput{RunID: r.ID, Nodes: []stateport.Node{{NodeID: "build", Path: path, Attempt: 1, PodUID: "replacement", PodReplaced: true, Status: stepmodel.StepFailed}}}))
	}
	return s, r, path
}

func checkUnrecordedHoldCase(t *testing.T, tc unrecordedHoldCase) {
	t.Helper()
	s, r, path := unrecordedHoldFixture(t, tc)
	var err error
	r, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if tc.name != "held-active" {
		status := stepmodel.RunFailed
		if tc.name == "cancelled" || tc.name == "held-cancelled" {
			_, err = s.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
			requireOK(t, err)
			r, err = s.Run(t.Context(), r.ID)
			requireOK(t, err)
			status = stepmodel.RunCancelled
		}
		requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: status, Failure: &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: path, Retry: stepmodel.RetryHint{Action: stepmodel.RetryNone}}}))
	}
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), s.path, testOptions())
	requireOK(t, err)
	defer reopened.Close()
	assertUnrecordedStats(t, reopened, r, tc.want)
}

func TestAssistStatsReasonsPartitionFailures(t *testing.T) {
	s, r := statsFixture(t)
	steps := []stepmodel.RunStep{{Path: "secret", Status: stepmodel.StepFailed}}
	for _, path := range []string{"lost-a", "lost-b", "legacy"} {
		steps = append(steps, stepmodel.RunStep{Path: path, Status: stepmodel.StepFailed})
		if path != "legacy" {
			r.Admission.Plan.Entries = append(r.Admission.Plan.Entries, admissioncontract.PlanEntry{Path: path, HoldArmed: true})
		}
	}
	_, err := s.writer.ExecContext(t.Context(), `UPDATE native_steps SET value=? WHERE run_id=?`, encode(steps), r.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,'$.plan',json(?)) WHERE id=?`, encode(r.Admission.Plan), r.ID)
	requireOK(t, err)
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(3 * time.Hour)})
	requireOK(t, err)
	c := got.Totals
	want := []model.AssistReasonCount{{Reason: "armed hold not recorded", Count: 2}, {Reason: "hold decision not recorded", Count: 1}}
	if c.HoldsOffered != 5 || c.HoldsNotOffered != 1 || c.FailedStepsWithoutRecordedHold != 3 || !reflect.DeepEqual(c.UnrecordedHoldReasons, want) {
		t.Fatal("offered, refused and unrecorded failures do not partition", c)
	}
}

func TestAssistStatsTerminalResumeHasNoHoldIntent(t *testing.T) {
	s := testStore(t)
	_, input := resumeAcceptance(t, s)
	r, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	path := r.Admission.Plan.Entries[0].Path
	r.Admission.Plan.Entries[0].HoldArmed = true
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,'$.plan',json(?)) WHERE id=?`, encode(r.Admission.Plan), r.ID)
	requireOK(t, err)
	requireOK(t, s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: path, Status: stepmodel.StepFailed, StartedAt: new(r.CreatedAt)}}}))
	r, err = s.Run(t.Context(), r.ID)
	requireOK(t, err)
	requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
	timing := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "observed", Sequence: 1,
		Attempts: []stepmodel.NativeAttemptTiming{{Containers: []stepmodel.NativeContainerTiming{{Name: "main", Started: new(r.CreatedAt)}}}}}
	requireOK(t, s.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: timing, Steps: map[string]stepmodel.NativeTiming{path: timing}}))
	assertUnrecordedStats(t, s, r, "armed hold not recorded")
}
