package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type failureWithheldCase struct {
	name, reason, cause, evidence string
	code                          int32
	withheld                      bool
}

func TestFailureEvidenceWithheldOnlyForAdditionalDetail(t *testing.T) {
	for _, tc := range []failureWithheldCase{
		{"exit1", "Error", "", "Workflow node: Error (exit code 1)\nPod: Failed\nContainer main: Error exit 1", 1, false},
		{"argo-exit1", "Error", "", "Workflow node: main: Error (exit code 1)\nPod: Failed\nContainer main: Error exit 1", 1, false},
		{"pod-failed-conditions", "Error", "", "Container main: Error exit 1\nPod condition Ready: False PodFailed\nPod condition ContainersReady: False PodFailed", 1, false},
		{"pod-completed-conditions", "Error", "", "Container main: Error exit 1\nPod condition Ready: False PodCompleted\nPod condition ContainersReady: False PodCompleted", 1, false},
		{"condition-message", "Error", "", "Container main: Error exit 1\nPod condition Ready: False PodFailed additional RAW_SENTINEL", 1, true},
		{"unknown-condition-reason", "Error", "", "Container main: Error exit 1\nPod condition Ready: False CustomReason", 1, true},
		{"nonterminal-condition", "Error", "", "Container main: Error exit 1\nPod condition Ready: False ContainersNotReady", 1, true},
		{"unknown-condition-type", "Error", "", "Container main: Error exit 1\nPod condition CustomReady: False PodFailed", 1, true},
		{"disruption", "Error", "", "Container main: Error exit 1\nPod condition DisruptionTarget: True TerminationByKubelet RAW_SENTINEL", 1, true},
		{"unknown-prefix", "Error", "", "Workflow node: unrelated: Error (exit code 1)\nContainer main: Error exit 1", 1, true},
		{"bare-exit1", "Error", "", "Error (exit code 1)", 1, false},
		{"exit1-no-message", "Error", "", "Container main: Error exit 1", 1, false},
		{"facts-only", "Error", "", "", 1, false},
		{"oom", "OOMKilled", "oom", "Container main: OOMKilled exit 137 memory cgroup exceeded RAW_SENTINEL", 137, true},
		{"evicted", "Evicted", "memory_pressure", "Pod: Evicted node memory below threshold RAW_SENTINEL", 137, true},
		{"extra-message", "Error", "", "Container main: Error exit 1\nWorkflow node: failure before log capture RAW_SENTINEL", 1, true},
		{"continuation", "Error", "", "Container main: Error exit 1\n  additional RAW_SENTINEL", 1, true},
		{"unknown-reason", "PRIVATE_SENTINEL", "", "Container main: PRIVATE_SENTINEL exit 1", 1, true},
		{"different-exit", "Error", "", "Container main: Error exit 2", 1, true},
	} {
		for _, reader := range []actor.Actor{caller(), admin()} {
			t.Run(tc.name+"/"+reader.Identity, func(t *testing.T) {
				tc.check(t, reader)
			})
		}
	}
}

func (tc failureWithheldCase) check(t *testing.T, reader actor.Actor) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Origin.WorkflowUID = "own-workflow"
	d := &stepmodel.NativeDiagnostic{Source: "pod", Cause: tc.cause, WorkflowUID: "own-workflow", Evidence: tc.evidence,
		FailureFacts: []stepmodel.FailureFact{{Kind: "Pod", UID: "own-pod", Reason: tc.reason, ExitCode: new(tc.code)}}}
	r.Diagnostic = d
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepFailed, DisplayReason: "exited with code 1", Diagnostic: d}})
	for _, summary := range failureReadViews(t, f, reader) {
		details := []string{summary.Detail}
		for _, step := range summary.Steps {
			details = append(details, step.Detail)
		}
		for _, detail := range details {
			tc.checkDetail(t, reader, detail)
		}
		if !reader.Admin {
			assertNativeDisclosure(t, summary)
		}
	}
	if d.Evidence != tc.evidence || d.FailureFacts[0].Reason != tc.reason {
		t.Fatal("stored evidence mutated")
	}
}

func failureReadViews(t *testing.T, f *fixture, reader actor.Actor) []stepmodel.RunSummary {
	t.Helper()
	get, err := f.s.RunGet(t.Context(), reader, viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	list, err := f.s.RunList(t.Context(), reader, viewQuery{})
	if err != nil {
		t.Fatal(err)
	}
	status, err := f.s.Status(t.Context(), reader, viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	wait, err := f.s.RunWait(t.Context(), reader, viewQuery{ID: runID}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	repos := listRepos(t, f, apicontract.Caller{Actor: reader}, true)
	return []stepmodel.RunSummary{get.RunSummary, list.Runs[0].RunSummary, status, *wait.Run, *repos.Repositories[0].LatestRun}
}

func (tc failureWithheldCase) checkDetail(t *testing.T, reader actor.Actor, detail string) {
	t.Helper()
	if reader.Admin {
		if !strings.HasSuffix(detail, strings.TrimSpace("Failure evidence:\n"+tc.evidence)) || strings.Contains(detail, "read the step log") {
			t.Fatal("admin evidence changed", detail)
		}
		return
	}
	if strings.Contains(detail, "detail withheld: admin only") != tc.withheld || strings.Contains(detail, "ask the operator for the raw evidence") != tc.withheld || strings.Contains(detail, "read the step log") == tc.withheld {
		t.Fatal("wrong evidence guidance", detail)
	}
}

func TestFailureEvidenceRedundancyRequiresBoundFacts(t *testing.T) {
	for _, uid := range []string{"", "foreign-workflow"} {
		f := setup(t)
		r := f.seed(stepmodel.RunFailed)
		r.Origin.WorkflowUID = "own-workflow"
		r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", WorkflowUID: uid, Evidence: "Pod condition Ready: False PodFailed\nPod condition ContainersReady: False PodCompleted",
			FailureFacts: []stepmodel.FailureFact{{Kind: "Pod", Reason: "Error", ExitCode: new(int32(1))}}}
		f.store.native.SeedRun(r)
		get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(get.Detail, "detail withheld: admin only") || get.Diagnostic != nil && len(get.Diagnostic.FailureFacts) != 0 {
			t.Fatal("unbound facts affected disclosure", get)
		}
	}
}
