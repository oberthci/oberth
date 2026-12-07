package stateport

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Cancel at a chosen cooperative checkpoint, without depending on CPU speed or
// scheduling. Err always reports the underlying standard context's actual state.
type statsCancelContext struct {
	context.Context
	checks, at int
	cancel     context.CancelFunc
}

func (c *statsCancelContext) Err() error {
	c.checks++
	if c.checks == c.at {
		c.cancel()
	}
	return c.Context.Err()
}

func TestAssistStatsAggregationCancellation(t *testing.T) {
	first := savedStatsEvidence()
	second := savedStatsEvidence()
	second.Run.Repo = "origin/team/second"
	second.Run.Steps = []stepmodel.RunStep{{Path: "ordinary", Status: stepmodel.StepFailed}, {Path: "held", Status: stepmodel.StepHeld}}
	second.Run.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "ordinary", HoldArmed: true}, {Path: "unarmed", HoldRefusal: "reads a secret"}}
	second.Run.Assistance.Steps = []string{"held"}
	second.Audits = append(second.Audits, AssistStatsAudit{HoldAudit: HoldAudit{RefusalReason: "refused"}})
	second.Audits[0].Cycle.Generation++ // unmatched resumes also poll cancellation
	facts := []AssistStatsRun{first, second}
	probe := &statsCancelContext{Context: t.Context()}
	var whole AssistStatsAccumulator
	if _, err := whole.Add(probe, facts); err != nil {
		t.Fatal(err)
	}
	if probe.checks == 0 {
		t.Fatal("aggregation did not observe its context")
	}
	firstProbe := &statsCancelContext{Context: t.Context()}
	var prefix AssistStatsAccumulator
	if _, err := prefix.Add(firstProbe, facts[:1]); err != nil {
		t.Fatal(err)
	}
	for at := 1; at <= probe.checks; at++ {
		t.Run(fmt.Sprint(at), func(t *testing.T) {
			wantN := 0
			if at >= firstProbe.checks {
				wantN = 1
			}
			if at == probe.checks {
				wantN = len(facts)
			}
			assertStatsCanceledPrefix(t, facts, at, wantN)
		})
	}
}

func assertStatsCanceledPrefix(t *testing.T, facts []AssistStatsRun, at, wantN int) {
	t.Helper()
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &statsCancelContext{Context: parent, at: at, cancel: cancel}
	var a AssistStatsAccumulator
	n, err := a.Add(ctx, facts)
	if n != wantN {
		t.Fatal("completed prefix lost", n, wantN)
	}
	if !errors.Is(err, context.Canceled) || ctx.checks != at {
		t.Fatal("aggregation ignored cancellation", n, err, ctx.checks, at)
	}
	got, repos := a.Result()
	want, wantRepos := AggregateAssistStats(facts[:n])
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(repos, wantRepos) {
		t.Fatal("incomplete run leaked into aggregate", n, got, repos)
	}
}

func TestAssistStatsAggregationInterruptsNativeEvidence(t *testing.T) {
	f := savedStatsEvidence()
	f.Cycles, f.Nodes, f.Audits = nil, nil, nil
	for i := range 4000 {
		f.Run.Steps = append(f.Run.Steps, stepmodel.RunStep{Path: fmt.Sprint(i), Status: stepmodel.StepFailed})
	}
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &statsCancelContext{Context: parent, at: 2000, cancel: cancel}
	var a AssistStatsAccumulator
	n, err := a.Add(ctx, []AssistStatsRun{f, savedStatsEvidence()})
	if n != 0 || !errors.Is(err, context.Canceled) || ctx.checks != 2000 {
		t.Fatal("native evidence ran past cancellation", n, err, ctx.checks)
	}
	got, repos := a.Result()
	want, wantRepos := AggregateAssistStats(nil)
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(repos, wantRepos) {
		t.Fatal("cancelled run entered totals or repository list", got, repos)
	}
}

func TestAssistStatsIndexedReasonsPreservePrecedence(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunFailed, stepmodel.RunCancelled} {
		f := indexedReasonFixture(status)
		got, repos := AggregateAssistStats([]AssistStatsRun{f})
		reasons := map[string]int{"hold observed without cycle": 2}
		if status == stepmodel.RunCancelled {
			reasons["cancelled; hold not recorded"] = 3
		} else {
			reasons["armed hold not recorded"] = 1
			reasons["hold decision not recorded"] = 2
		}
		if got.AssistedFailedRuns != 1 || got.HoldsNotOffered != 1 || got.FailedStepsWithoutRecordedHold != 5 || !reflect.DeepEqual(got.UnrecordedHoldReasons, reasonCounts(reasons)) || len(repos) != 1 || !reflect.DeepEqual(got, repos[0].AssistStatsCounts) {
			t.Fatal("indexed reasons changed precedence", status, got, repos)
		}
	}
}

func indexedReasonFixture(status stepmodel.RunStatus) AssistStatsRun {
	f := savedStatsEvidence()
	f.Run.Status = status
	f.Cycles, f.Nodes, f.Audits = nil, nil, nil
	f.Run.Origin.AssistanceExclusion = model.AssistanceExclusion{Step: "observed", Reason: model.AssistanceHeld}
	for _, path := range []string{"observed", "duplicate", "armed", "ordinary", "timeout", "history"} {
		f.Run.Steps = append(f.Run.Steps, stepmodel.RunStep{Path: path, Status: stepmodel.StepFailed})
	}
	f.Run.Steps = append(f.Run.Steps, stepmodel.RunStep{Path: "duplicate", Status: stepmodel.StepHeld}, stepmodel.RunStep{Path: "duplicate", Diagnostic: &stepmodel.NativeDiagnostic{HoldReportUnavailable: true}})
	for i := range f.Run.Steps {
		if f.Run.Steps[i].Path == "timeout" || f.Run.Steps[i].Path == "history" {
			f.Run.Steps[i].FailureClass = stepmodel.FailureDeadline
		}
	}
	f.Run.Assistance.Steps = []string{"history"}
	f.Run.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "armed", HoldArmed: true}}
	return f
}
