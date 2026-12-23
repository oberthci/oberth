package stateport_test

import (
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestArmedEvidenceChecksEveryNativeAttempt(t *testing.T) {
	plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", HoldEligible: true, HoldArmed: true}}}
	for _, test := range []struct {
		name     string
		nodes    []stateport.Node
		excluded bool
	}{
		{"missing", nil, true},
		{"failed", []stateport.Node{{Path: "build", Status: stepmodel.StepFailed}}, true},
		{"unknown", []stateport.Node{{Path: "build", Status: stepmodel.StepUnknown}}, true},
		{"skipped", []stateport.Node{{Path: "build", Status: stepmodel.StepSkipped}}, true},
		{"never_run_skip", []stateport.Node{{Path: "build", Status: stepmodel.StepSkipped, NeverRunSkip: true}}, false},
		{"skip_with_pod", []stateport.Node{{Path: "build", Status: stepmodel.StepSkipped, NeverRunSkip: true, PodName: "executed"}}, true},
		{"skip_with_exit", []stateport.Node{{Path: "build", Status: stepmodel.StepSkipped, NeverRunSkip: true, Exit: new(0)}}, true},
		{"failed_skip_mark", []stateport.Node{{Path: "build", Status: stepmodel.StepFailed, NeverRunSkip: true}}, true},
		{"restarted_passed", []stateport.Node{{Path: "build", Status: stepmodel.StepPassed, PodRestarted: true}}, true},
		{"restarted_skipped", []stateport.Node{{Path: "build", Status: stepmodel.StepSkipped, NeverRunSkip: true, PodRestarted: true}}, true},
		{"passed", []stateport.Node{{Path: "build", Status: stepmodel.StepPassed}}, false},
		{"retry_passed", []stateport.Node{{Path: "build", Attempt: 2, Status: stepmodel.StepPassed, PodUID: "final-pod", PodContinuity: true}, {Path: "build", Attempt: 1, Status: stepmodel.StepFailed}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			for i := range test.nodes {
				if !test.nodes[i].NeverRunSkip {
					test.nodes[i].PodUID, test.nodes[i].PodContinuity = "pod", true
				}
			}
			if got := (stateport.ArmedStepExclusion(plan, test.nodes).Reason != ""); got != test.excluded {
				t.Fatal("wrong evidence decision", got, test)
			}
		})
	}
	plan.Entries = append(plan.Entries, admissioncontract.PlanEntry{Path: "unarmed", HoldEligible: true})
	mixed := []stateport.Node{{Path: "build", Status: stepmodel.StepPassed, PodUID: "one", PodContinuity: true}, {Path: "unarmed", Status: stepmodel.StepFailed, PodUID: "two", PodContinuity: true}}
	if stateport.ArmedStepExclusion(plan, mixed).Reason != "" {
		t.Fatal("eligible unarmed tolerated failure excluded run")
	}
	mixed[1].Status, mixed[1].PodRestarted = stepmodel.StepPassed, true
	if stateport.ArmedStepExclusion(plan, mixed).Reason == "" {
		t.Fatal("unarmed sibling restart escaped the armed run continuity rule")
	}
	plan.Entries[0].HoldArmed = false
	if stateport.ArmedStepExclusion(plan, nil).Reason != "" {
		t.Fatal("eligibility excluded an unarmed run")
	}
}
func TestUnarmedDynamicEvidenceRemainsOrdinary(t *testing.T) {
	plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "loop", Dynamic: true}}}
	nodes := []stateport.Node{{Path: "loop(0:a)", Status: stepmodel.StepPassed}, {Path: "loop(1:b)", Status: stepmodel.StepFailed}}
	if stateport.ArmedStepExclusion(plan, nodes).Reason != "" {
		t.Fatal("unarmed failed loop changed evidence eligibility")
	}
	nodes[1].Status = stepmodel.StepPassed
	if stateport.ArmedStepExclusion(plan, nodes).Reason != "" {
		t.Fatal("successful loop lost eligibility")
	}
}

func TestUnarmedParentRetryHistoryIsOrdinary(t *testing.T) {
	plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "group.build"}}}
	nodes := []stateport.Node{{Path: "group.build", Attempt: 9, Order: []int{0, 9}, Status: stepmodel.StepFailed}, {Path: "group.build", Attempt: 1, Order: []int{1, 0}, Status: stepmodel.StepPassed}}
	if stateport.ArmedStepExclusion(plan, nodes).Reason != "" {
		t.Fatal("unarmed parent retry changed evidence eligibility")
	}
}

func TestPodReplacementEvidenceUsesWholeRun(t *testing.T) {
	plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", HoldArmed: true}, {Path: "other"}}}
	for _, path := range []string{"build", "other"} {
		nodes := []stateport.Node{{NodeID: "other-final", Path: "other", Attempt: 2, Status: stepmodel.StepPassed, PodUID: "other-pod", PodContinuity: true}, {NodeID: "final", Path: "build", Attempt: 2, Status: stepmodel.StepPassed, PodUID: "final-pod", PodContinuity: true}, {NodeID: "old", Path: path, Attempt: 1, Status: stepmodel.StepPassed, PodReplaced: true, PodUID: "old-pod", PodContinuity: true}}
		if stateport.ArmedStepExclusion(plan, nodes).Reason == "" {
			t.Fatal("replacement was hidden by a later attempt or unarmed sibling", path)
		}
		unarmed := plan.Clone()
		unarmed.Entries[0].HoldArmed = false
		if stateport.ArmedStepExclusion(unarmed, nodes).Reason != "" {
			t.Fatal("replacement excluded an unarmed run", path)
		}
	}
}

func TestPodContinuityEvidenceUsesWholeRun(t *testing.T) {
	plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", HoldArmed: true}, {Path: "other"}}}
	for _, path := range []string{"build", "other"} {
		for _, uid := range []string{"", "late-pod"} {
			nodes := []stateport.Node{{NodeID: "other-final", Path: "other", Attempt: 2, Status: stepmodel.StepPassed, PodUID: "other-pod", PodContinuity: true}, {NodeID: "final", Path: "build", Attempt: 2, Status: stepmodel.StepPassed, PodUID: "proven", PodContinuity: true}, {NodeID: "old", Path: path, Attempt: 1, Status: stepmodel.StepPassed, PodUID: uid}}
			if stateport.ArmedStepExclusion(plan, nodes).Reason == "" {
				t.Fatal("unproven Pod continuity became evidence", path, uid)
			}
			unarmed := plan.Clone()
			unarmed.Entries[0].HoldArmed = false
			if stateport.ArmedStepExclusion(unarmed, nodes).Reason != "" {
				t.Fatal("unarmed run lost evidence", path, uid)
			}
		}
	}
}

func TestArmedEarlierAttemptCannotBecomeEvidence(t *testing.T) {
	plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "group.build", HoldArmed: true}}}
	for _, status := range []stepmodel.StepStatus{stepmodel.StepFailed, stepmodel.StepUnknown, stepmodel.StepSkipped} {
		for _, reversed := range []bool{false, true} {
			nodes := []stateport.Node{
				{NodeID: "old", Path: "group.build", Attempt: 1, Order: []int{0, 0}, Status: status, Exit: new(7), PodUID: "old-pod", PodContinuity: true},
				{NodeID: "new", Path: "group.build", Attempt: 2, Order: []int{1, 0}, Status: stepmodel.StepPassed, Exit: new(0), PodUID: "new-pod", PodContinuity: true},
			}
			if reversed {
				nodes[0], nodes[1] = nodes[1], nodes[0]
			}
			want := model.AssistanceExclusion{Reason: model.AssistanceHoldUnknown, Step: "group.build"}
			if got := stateport.ArmedStepExclusion(plan, nodes); got != want {
				t.Fatal("earlier potentially held attempt lost its exclusion cause", got, want, status, reversed)
			}
		}
	}
}

func TestEachPodReplacementFlagAloneExcludes(t *testing.T) {
	plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "armed", HoldArmed: true}, {Path: "build"}}}
	for _, flag := range []string{"restarted", "replaced"} {
		build := stateport.Node{NodeID: "build", Path: "build", Attempt: 1, Status: stepmodel.StepPassed, PodUID: "build-pod-two", PodContinuity: true, PodRestarted: flag == "restarted", PodReplaced: flag == "replaced"}
		nodes := []stateport.Node{{NodeID: "armed", Path: "armed", Attempt: 1, Status: stepmodel.StepPassed, PodUID: "armed-pod", PodContinuity: true}, build}
		if got := stateport.ArmedStepExclusion(plan, nodes); got != (model.AssistanceExclusion{Reason: model.AssistancePodReplaced, Step: "build"}) {
			t.Fatal("one replacement flag must exclude as 'pod replaced · build'", flag, got)
		}
		unarmed := plan.Clone()
		unarmed.Entries[0].HoldArmed = false
		if got := stateport.ArmedStepExclusion(unarmed, nodes); got.Reason != "" {
			t.Fatal("replacement flag excluded an unarmed run", flag, got)
		}
	}
}
