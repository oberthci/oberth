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
		{"workflow-child", "Error", "", "Container main: Error exit 1\nWorkflow: child 'run-wf-node' failed", 1, false},
		{"workflow-node-child", "Error", "", "Container main: Error exit 1\nWorkflow node: child 'run-wf-node' failed", 1, false},
		{"workflow-node-event-child", "Error", "", "Container main: Error exit 1\nWorkflow event WorkflowNodeFailed: Failed node run-wf: child 'run-wf-node' failed", 1, false},
		{"pod-node-event-child", "Error", "", "Container main: Error exit 1\nPod event WorkflowNodeFailed: Failed node run-wf: child 'run-wf-node' failed", 1, false},
		{"workflow-event-child", "Error", "", "Container main: Error exit 1\nWorkflow event WorkflowFailed: child 'run-wf-node' failed", 1, false},
		{"workflow-child-extra", "Error", "", "Container main: Error exit 1\nWorkflow: child 'run-wf-node' failed: RAW_SENTINEL", 1, true},
		{"workflow-child-continuation", "Error", "", "Container main: Error exit 1\nWorkflow event WorkflowFailed: child 'run-wf-node' failed\n  RAW_SENTINEL", 1, true},
		{"workflow-child-malformed", "Error", "", "Container main: Error exit 1\nWorkflow: child 'run-wf-node RAW_SENTINEL' failed", 1, true},
		{"workflow-child-empty", "Error", "", "Container main: Error exit 1\nWorkflow: child '' failed", 1, true},
		{"workflow-child-oom", "OOMKilled", "oom", "Workflow: child 'run-wf-node' failed", 137, true},
		{"sandbox-not-ready", "Error", "", "Container main: Error exit 1\nPod condition PodReadyToStartContainers: False PodSandboxNotReady pod sandbox is not ready", 1, false},
		{"sandbox-not-ready-extra", "Error", "", "Container main: Error exit 1\nPod condition PodReadyToStartContainers: False PodSandboxNotReady pod sandbox is not ready RAW_SENTINEL", 1, true},
		{"argo-exit1", "Error", "", "Workflow node: main: Error (exit code 1)\nPod: Failed\nContainer main: Error exit 1", 1, false},
		{"pod-failed-conditions", "Error", "", "Container main: Error exit 1\nPod condition Ready: False PodFailed\nPod condition ContainersReady: False PodFailed", 1, false},
		{"pod-completed-conditions", "Error", "", "Container main: Error exit 1\nPod condition Ready: False PodCompleted\nPod condition ContainersReady: False PodCompleted", 1, false},
		{"condition-message", "Error", "", "Container main: Error exit 1\nPod condition Ready: False PodFailed additional RAW_SENTINEL", 1, true},
		{"unknown-condition-reason", "Error", "", "Container main: Error exit 1\nPod condition Ready: False CustomReason", 1, true},
		{"nonterminal-condition", "Error", "", "Container main: Error exit 1\nPod condition Ready: False ContainersNotReady", 1, false},
		{"unknown-condition-type", "Error", "", "Container main: Error exit 1\nPod condition CustomReady: False PodFailed", 1, true},
		{"disruption", "Error", "", "Container main: Error exit 1\nPod condition DisruptionTarget: True TerminationByKubelet RAW_SENTINEL", 1, true},
		{"unknown-prefix", "Error", "", "Workflow node: unrelated: Error (exit code 1)\nContainer main: Error exit 1", 1, true},
		{"bare-exit1", "Error", "", "Error (exit code 1)", 1, false},
		{"exit1-no-message", "Error", "", "Container main: Error exit 1", 1, false},
		{"facts-only", "Error", "", "", 1, false},
		{"bare-not-ready", "Error", "", "Container main: Error exit 1\nPod condition Ready: False\nPod condition ContainersReady: False", 1, false},
		{"sandbox-stopped", "Error", "", "Container main: Error exit 1\nPod condition PodReadyToStartContainers: False", 1, false},
		{"sandbox-failure", "Error", "", "Container main: Error exit 1\nPod condition PodReadyToStartContainers: False FailedCreatePodSandBox network plugin failed RAW_SENTINEL", 1, true},
		{"unready-containers", "Error", "", "Container main: Error exit 1\nPod condition Ready: False ContainersNotReady containers with unready status: [main]\nPod condition ContainersReady: False ContainersNotReady containers with unready status: [main]", 1, false},
		{"scheduled", "Error", "", "Container main: Error exit 1\nPod condition PodScheduled: True\nPod event PodScheduled: Successfully assigned ci/build to worker\nPod event Scheduled: Successfully assigned ci/build to worker\nPod event Pulled: Container image already present on machine\nPod event Created: Created container: main\nPod event Started: Started container main", 1, false},
		{"cold-image", "Error", "", "Container main: Error exit 1\nPod event Pulling: Pulling image alpine:3.22\nPod event Pulled: Successfully pulled image alpine:3.22", 1, false},
		{"prior-success", "Error", "", "Container main: Error exit 1\nWorkflow event WorkflowNodeSucceeded: Succeeded node build.setup", 1, false},
		{"restart-backoff", "Error", "", "Container main: Error exit 1\nPod event BackOff: Back-off restarting failed container main in pod build_ci(own-pod)\nContainer waiting main: CrashLoopBackOff Back-off 10s restarting failed container=main pod=build_ci(own-pod)", 1, false},
		{"image-auth-backoff", "Error", "", "Container main: Error exit 1\nPod event BackOff: Back-off pulling image private.example/build\nPod event Failed: Failed to pull image: unauthorized RAW_SENTINEL", 1, true},
		{"workflow-event-policy", "Error", "", "Container main: Error exit 1\nWorkflow event WorkflowFailed: admission webhook denied the request RAW_SENTINEL", 1, true},
		{"node-event-policy", "Error", "", "Container main: Error exit 1\nWorkflow event WorkflowNodeFailed: Failed node build: admission webhook denied the request RAW_SENTINEL", 1, true},
		{"workflow-event-exit", "Error", "", "Container main: Error exit 1\nWorkflow event WorkflowFailed: main: Error (exit code 1)\nWorkflow event WorkflowNodeFailed: Failed node build: main: Error (exit code 1)", 1, false},
		{"policy", "Error", "", "Container main: Error exit 1\nWorkflow event FailedCreate: admission webhook denied the request RAW_SENTINEL", 1, true},
		{"unschedulable", "Error", "", "Container main: Error exit 1\nPod condition PodScheduled: False Unschedulable 0/3 nodes are available RAW_SENTINEL", 1, true},
		{"node-pressure", "Error", "", "Container main: Error exit 1\nNode condition MemoryPressure: True KubeletHasInsufficientMemory RAW_SENTINEL", 1, true},
		{"oom-code-only", "OOMKilled", "oom", "Container main: OOMKilled exit 137", 137, true},
		{"eviction-code-only", "Evicted", "memory_pressure", "Pod: Evicted", 137, true},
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
	repoDefaultTopic(f)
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
	for _, evidence := range []string{
		"Pod condition Ready: False PodFailed\nPod condition ContainersReady: False PodCompleted",
		"Workflow: child 'run-wf-node' failed",
		"Workflow node: child 'run-wf-node' failed",
		"Workflow event WorkflowNodeFailed: Failed node run-wf: child 'run-wf-node' failed",
		"Pod event WorkflowNodeFailed: Failed node run-wf: child 'run-wf-node' failed",
		"Workflow event WorkflowFailed: child 'run-wf-node' failed",
		"Pod condition PodReadyToStartContainers: False PodSandboxNotReady pod sandbox is not ready",
	} {
		for _, uid := range []string{"", "foreign-workflow"} {
			t.Run(evidence+"/"+uid, func(t *testing.T) {
				f := setup(t)
				r := f.seed(stepmodel.RunFailed)
				r.Origin.WorkflowUID = "own-workflow"
				r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", WorkflowUID: uid, Evidence: evidence,
					FailureFacts: []stepmodel.FailureFact{{Kind: "Pod", Reason: "Error", ExitCode: new(int32(1))}}}
				f.store.native.SeedRun(r)
				get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(get.Detail, "detail withheld: admin only") || get.Diagnostic != nil && len(get.Diagnostic.FailureFacts) != 0 {
					t.Fatal("unbound facts affected disclosure", get)
				}
			})
		}
	}
}
