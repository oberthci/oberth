package store

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStatsEveryRowAndDurableRead(t *testing.T) {
	s, r := statsFixture(t)
	head := independentHead(t, s.readers)
	before, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	q := stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: testOptions().Clock().Add(time.Hour), Repositories: []string{r.Repo}}
	got, err := s.AssistStats(t.Context(), q)
	requireOK(t, err)
	c := got.Totals
	assertDurableStatsActivity(t, c, r)
	if got.Partial {
		t.Fatal("fixture unexpectedly partial")
	}
	for _, row := range []struct {
		name      string
		got, want int
	}{
		{"failed runs", c.AssistedFailedRuns, 1}, {"failed steps", c.FailedSteps, 3}, {"offered", c.HoldsOffered, 5}, {"not offered", c.HoldsNotOffered, 1},
		{"exec", c.ExecSessions, 2}, {"resumes", c.Resumes, 3}, {"passed", c.ResumedPassedRuns, 1},
		{"failed again", c.ResumedFailedRuns, 1}, {"captured", c.PatchesCaptured, 2}, {"released", c.ReleasedHolds, 1}, {"expired", c.ExpiredHolds, 1},
	} {
		if row.got != row.want {
			t.Fatalf("%s: %d want %d", row.name, row.got, row.want)
		}
	}

	if !reflect.DeepEqual(c.NotOfferedReasons, []model.AssistReasonCount{{Reason: "not armed: reads a secret", Count: 1}}) || len(c.Refusals) != 1 || got.RefusalsSince == nil {
		t.Fatal("reason rows or coverage", c, got.RefusalsSince)
	}
	assertStatsFixtureDurations(t, c)

	if len(got.Repositories) != 1 || !reflect.DeepEqual(got.Repositories[0].AssistStatsCounts, c) {
		t.Fatal("repository totals diverge", got)
	}
	after, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if !reflect.DeepEqual(before, after) || independentHead(t, s.readers) != head {
		t.Fatal("stats mutated durable state")
	}
	raw, err := json.MarshalIndent(got, "", "  ")
	requireOK(t, err)
	t.Log(string(raw))
}

func assertStatsFixtureDurations(t *testing.T, c model.AssistStatsCounts) {
	t.Helper()
	if c.HoldToResumeSamples != 3 || c.StepsContinued != 3 || c.SuccessfulContinuations != 2 {
		t.Fatal("duration sample counts", c)
	}
	for _, row := range []struct {
		name string
		got  *float64
		want float64
	}{
		{"hold median", c.HoldToResumeSeconds, 300},
	} {
		if row.got == nil || *row.got != row.want {
			t.Fatalf("%s: %v want %v", row.name, row.got, row.want)
		}
	}
}

func statsFixture(t *testing.T) (*Store, stateport.Run) {
	t.Helper()
	s, r := assistFixture(t)
	now := testOptions().Clock()
	r.CreatedAt, r.StartedAt, r.Status = now.Add(-2*time.Hour), new(now.Add(-2*time.Hour)), stepmodel.RunPassed
	r.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "build", HoldArmed: true}, {Path: "deploy", HoldArmed: true}, {Path: "test", HoldArmed: true}, {Path: "lint", HoldArmed: true}, {Path: "secret", HoldRefusal: "reads a secret"}}
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=?,status=?,admission=json_set(admission,'$.plan',json(?)) WHERE id=?`, encode(r.RunSummary), r.Status, encode(r.Admission.Plan), r.ID)
	requireOK(t, err)
	for i, v := range []struct {
		step, outcome string
		generation    int64
		held, resumed time.Duration
		patch         bool
	}{
		{"build", "failed", 1, -80 * time.Minute, -75 * time.Minute, false},
		{"build", "passed", 2, -60 * time.Minute, -50 * time.Minute, true},
		{"deploy", "passed", 1, -20 * time.Minute, -15 * time.Minute, true},
		{"test", "abandoned", 1, -20 * time.Minute, 0, false},
		{"lint", "expired", 1, -20 * time.Minute, 0, false},
	} {
		patch, digest := "none", ""
		if v.patch {
			patch, digest = "sealed", strings.Repeat("a", 64)
		}
		_, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome,patch_state,patch_digest) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, r.ID, i+1, v.step, "operator", r.Origin.NativeUID(), v.step, "pod-"+v.step, v.generation, now.Add(v.held).Format(timestampFormat), now.Add(-time.Minute).Format(timestampFormat), v.outcome, patch, digest)
		requireOK(t, err)
		if v.resumed != 0 {
			statsAudit(t, s, r, stateport.AssistStatsAudit{HoldAudit: stateport.HoldAudit{NodeID: v.step, PodUID: "pod-" + v.step, Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: r.Origin.NativeUID(), Generation: v.generation}}, At: now.Add(v.resumed)})
		}
	}
	statsAudit(t, s, r, stateport.AssistStatsAudit{HoldAudit: stateport.HoldAudit{NodeID: "test", PodUID: "pod-test", Cycle: &stateport.AssistCycleChange{Operation: "abandon_ack", NativeUID: r.Origin.NativeUID(), Generation: 1}}, At: now.Add(-time.Minute)})
	for range 2 {
		statsAudit(t, s, r, stateport.AssistStatsAudit{HoldAudit: stateport.HoldAudit{NodeID: "build", PodUID: "pod-build", Cycle: &stateport.AssistCycleChange{Operation: "exec", NativeUID: r.Origin.NativeUID(), Generation: 1}}, At: now.Add(-79 * time.Minute)})
	}
	for _, n := range []stateport.Node{{NodeID: "build", Path: "build", PodUID: "pod-build", Status: stepmodel.StepPassed, StartedAt: new(now.Add(-90 * time.Minute))}, {NodeID: "deploy", Path: "deploy", PodUID: "pod-deploy", Status: stepmodel.StepPassed, StartedAt: new(now.Add(-30 * time.Minute))}, {NodeID: "secret", Path: "secret", Status: stepmodel.StepFailed}} {
		_, err = s.writer.ExecContext(t.Context(), `INSERT INTO nodes VALUES(?,?,?,?,?,?)`, r.ID, n.NodeID, n.Path, false, encode(n), 1)
		requireOK(t, err)
	}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO native_steps VALUES(?,?)`, r.ID, encode([]stepmodel.RunStep{{Path: "secret", Status: stepmodel.StepFailed}, {Path: "build", Status: stepmodel.StepPassed}, {Path: "deploy", Status: stepmodel.StepPassed}}))
	requireOK(t, err)
	statsAudit(t, s, r, stateport.AssistStatsAudit{HoldAudit: stateport.HoldAudit{RefusalReason: "hold generation changed"}, At: now.Add(-10 * time.Minute)})
	return s, r
}

func statsAudit(t *testing.T, s *Store, r stateport.Run, v stateport.AssistStatsAudit) {
	t.Helper()
	clock := s.options.Clock
	s.options.Clock = func() time.Time { return v.At }
	t.Cleanup(func() { s.options.Clock = clock })
	requireOK(t, s.RecordAction(t.Context(), model.AuditAction{Actor: "operator", Action: "run.assist", ResourceType: "run", ResourceID: r.ID, Details: encode(v.HoldAudit)}))
	s.options.Clock = clock
}

func TestAssistStatsWindowScopeAndUnknown(t *testing.T) {
	s, r := statsFixture(t)
	now := testOptions().Clock()
	for _, q := range []stateport.AssistStatsFilter{
		{Since: now.Add(-time.Hour), Until: now},
		{Since: now.Add(-3 * time.Hour), Until: now, Repositories: []string{}},
		{Since: now.Add(-3 * time.Hour), Until: now, Repositories: []string{"hidden/team/repo"}},
	} {
		got, err := s.AssistStats(t.Context(), q)
		requireOK(t, err)
		if got.Totals.HoldsOffered != 0 || got.Totals.MedianRunMinutes != nil || len(got.Repositories) != 0 {
			t.Fatal("scope/window leak or invented zero duration", got)
		}
	}
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.started_at',NULL,'$.status','failed'),status='failed' WHERE id=?`, r.ID)
	requireOK(t, err)
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: now.Add(-3 * time.Hour), Until: now})
	requireOK(t, err)
	if got.Totals.ResumedPassedRuns != 0 || got.Totals.ResumedFailedRuns != 1 || got.Totals.MedianRunMinutes != nil {
		t.Fatal(got)
	}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.status','passed'),status='passed' WHERE id=?`, r.ID)
	requireOK(t, err)
	got, err = s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: now.Add(-3 * time.Hour), Until: now})
	requireOK(t, err)
	if got.Totals.StepsContinued != 3 || got.Totals.SuccessfulContinuations != 2 || got.Totals.MedianRunMinutes != nil {
		t.Fatal("missing timestamps counted as zero", got)
	}
}

func TestHoldRefusalOnlyAppendsAudit(t *testing.T) {
	s, r := assistFixture(t)
	head := independentHead(t, s.readers)
	requireOK(t, s.RefuseHold(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldRefusal{RunID: r.ID, Step: "build", Reason: "hold pod changed"}))
	after, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	if !reflect.DeepEqual(r, after) || independentHead(t, s.readers).ID != head.ID+1 {
		t.Fatal("refusal changed run or lost audit")
	}
}

func assertDurableStatsActivity(t *testing.T, c model.AssistStatsCounts, r stateport.Run) {
	t.Helper()
	got := []any{c.RunCount, c.MedianExecSessionsPerRun, c.MedianHoldsOfferedPerRun, c.MedianResumesPerRun, c.SkewNote}
	want := []any{1, new(2.0), new(5.0), new(3.0), "one run exceeds 25% of activity"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("durable reader lost activity summaries", c)
	}
	for _, top := range [][]model.AssistRunContribution{c.TopExecRuns, c.TopHoldRuns} {
		if len(top) != 1 || top[0].ID != r.ID || top[0].Repo != r.Repo || top[0].SharePercent != 100 {
			t.Fatal("durable reader lost contributors", c)
		}
	}
}
