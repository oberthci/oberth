package argojob_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

type evictionCase struct{ name, message, cause, reason, resource, limit string }

func evictionCases() []evictionCase {
	return []evictionCase{
		{"root", `Usage of EmptyDir volume "root-scratch" exceeds the limit "6553Mi".`, "emptydir_limit", "Scratch volume full", "root-scratch", "6553Mi"},
		{"run", `Usage of EmptyDir volume "run-scratch" exceeds the limit "512Mi". `, "emptydir_limit", "Scratch volume full", "run-scratch", "512Mi"},
		{"container", `Container compile exceeded its local ephemeral storage limit "2Gi". `, "container_storage_limit", "Container ephemeral storage limit", "compile", "2Gi"},
		{"pod", "Pod ephemeral local storage usage exceeds the total limit of containers 3Gi. ", "pod_storage_limit", "Pod ephemeral storage limit", "", "3Gi"},
		{"memory", "The node was low on resource: memory.", "memory_pressure", "node memory pressure", "", ""},
		{"disk", "The node was low on resource: ephemeral-storage. Threshold quantity: 1Gi, available: 200Mi. Container main was using 2Gi, request is 0, has larger consumption of ephemeral-storage. ", "disk_pressure", "node disk pressure", "", ""},
		{"inodes", "The node was low on resource: inodes. Threshold quantity: 1000, available: 12. ", "disk_pressure", "node disk pressure", "", ""},
		{"pids", "The node was low on resource: pids. ", "pid_pressure", "node process pressure", "", ""},
		{"admission-memory", "Pod was rejected: The node had condition: [MemoryPressure]. ", "memory_pressure", "node memory pressure", "", ""},
		{"admission-disk", "Pod was rejected: The node had condition: [DiskPressure]. ", "disk_pressure", "node disk pressure", "", ""},
		{"admission-pid", "Pod was rejected: The node had condition: [PIDPressure]. ", "pid_pressure", "node process pressure", "", ""},
		{"admission-multiple", "Pod was rejected: The node had condition: [DiskPressure MemoryPressure PIDPressure]. ", "disk_pressure", "node disk pressure", "", ""},
		{"admission-multiple-memory", "Pod was rejected: The node had condition: [MemoryPressure DiskPressure]. ", "memory_pressure", "node memory pressure", "", ""},
		{"admission-multiple-pid", "Pod was rejected: The node had condition: [PIDPressure DiskPressure].", "pid_pressure", "node process pressure", "", ""},
		{"hold-state", `Usage of EmptyDir volume "oberth-hold-state" exceeds the limit "1Mi". `, "platform_volume_limit", "Platform volume full", "oberth-hold-state", "1Mi"},
		{"secret-bin", `Usage of EmptyDir volume "oberth-secret-bin" exceeds the limit "256Mi". `, "platform_volume_limit", "Platform volume full", "oberth-secret-bin", "256Mi"},
		{"hold-stage", `Usage of EmptyDir volume "oberth-hold-stage" exceeds the limit "1Gi". `, "platform_volume_limit", "Platform volume full", "oberth-hold-stage", "1Gi"},
		{"platform-future", `Usage of EmptyDir volume "oberth-future-volume" exceeds the limit "512Mi". `, "platform_volume_limit", "Platform volume full", "oberth-future-volume", "512Mi"},
		{"pod-usage", "The node was low on resource: memory. Threshold quantity: 100Mi, available: 12Mi. Pod private-pod was using 2Gi, request is 1Gi, has larger consumption of memory. Container private-container was using 2Gi, request is 1Gi, has larger consumption of memory. ", "memory_pressure", "node memory pressure", "", ""},
	}
}

func TestEvictionMessageClasses(t *testing.T) {
	t.Parallel()
	for _, tc := range evictionCases() {
		t.Run(tc.name, func(t *testing.T) {
			out := evictionProjection(t, tc.message)
			step := out.Steps[0]
			want := &stepmodel.NativeDiagnostic{Cause: tc.cause, Source: "pod", ResourceName: tc.resource, ResourceLimit: tc.limit, WorkflowUID: "workflow-uid", NativeUID: "pod-uid-one"}
			captured := []stepmodel.FailureFact{{Kind: "Pod", UID: want.NativeUID, ExitCode: new(int32(137))}}
			if !reflect.DeepEqual(step.Diagnostic.FailureFacts, captured) {
				t.Fatalf("wrong captured Pod exit facts: %+v", step.Diagnostic.FailureFacts)
			}
			if !reflect.DeepEqual(withoutCapturedEvidence(step.Diagnostic), want) {
				t.Fatalf("wrong eviction facts: %+v; want %+v", step.Diagnostic, want)
			}
			if step.DisplayReason != tc.reason || len(step.DisplayReason) > 40 || step.Detail != "Pod was evicted." {
				t.Fatal("wrong or raw eviction reason", step)
			}
			wantClass := stepmodel.FailureAuthor
			if tc.cause == "platform_volume_limit" {
				wantClass = stepmodel.FailureOperator
			} else if strings.HasSuffix(tc.cause, "_pressure") {
				wantClass = stepmodel.FailureInfrastructure
			}
			if step.FailureClass != wantClass {
				t.Fatal("wrong failure attribution", step.FailureClass)
			}
		})
	}
}

func evictionProjection(t *testing.T, message string) argojob.Observation {
	t.Helper()
	w := nativeWorkflow()
	w.Status.Phase = wf.WorkflowFailed
	n := nativeNode("one", ".build", wf.NodeFailed, 1)
	w.Status.Nodes[n.ID] = n
	p := nativePod(w, n, 137)
	p.Status.Reason, p.Status.Message = "Evicted", message
	return project(t, argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}})
}

func TestEvictionUnknownDropsRawText(t *testing.T) {
	t.Parallel()
	for _, message := range []string{
		"", "SENTINEL memory disk pid", `Usage of EmptyDir volume "scratch" exceeds the limit "secret-SENTINEL".`,
		`Usage of EmptyDir volume "bad/name" exceeds the limit "512Mi".`,
		`Usage of EmptyDir volume "scratch" exceeds the limit "512Mi". SENTINEL`,
		`SENTINEL Usage of EmptyDir volume "scratch" exceeds the limit "512Mi". `,
		`SENTINEL Container main exceeded its local ephemeral storage limit "512Mi". `,
		"SENTINEL Pod ephemeral local storage usage exceeds the total limit of containers 512Mi. ",
		"SENTINEL The node was low on resource: memory. ",
		"SENTINEL Pod was rejected: The node had condition: [DiskPressure]. ",
		"Pod was rejected: The node had condition: [DiskPressure]. SENTINEL",
		"Pod was rejected: The node had condition: [DiskPressure UnknownPressure]. ",
		"Pod was rejected: The node had condition: []. ",
		"Pod was rejected: The node had condition: [MemoryPressure].\n",
		"The node was low on resource: memory. SENTINEL", "The node was low on resource: cpu. ",
		"The node was low on resource: memory.\n", strings.Repeat("SENTINEL", 10000),
	} {
		out := evictionProjection(t, message)
		d := out.Steps[0].Diagnostic
		if out.Steps[0].DisplayReason != "Pod evicted" || d == nil || d.Cause != "eviction_other" || d.ResourceName != "" || d.ResourceLimit != "" {
			t.Fatalf("unknown eviction became a fact: %+v", d)
		}
		body, err := json.Marshal(withoutFailureEvidence(out))
		compositionOK(t, err)
		if strings.Contains(string(body), "SENTINEL") || out.Steps[0].Detail != "Pod was evicted." {
			t.Fatal("raw eviction escaped observation")
		}
	}
}

func TestEvictionRetainedAcrossPodDeletion(t *testing.T) {
	t.Parallel()
	for _, tc := range append(evictionCases(), evictionCase{name: "other", message: "unrecognized", cause: "eviction_other", reason: "Pod evicted"}) {
		t.Run(tc.name, func(t *testing.T) {
			first := evictionProjection(t, tc.message)
			w := nativeWorkflow()
			w.Status.Phase = wf.WorkflowFailed
			n := nativeNode("one", ".build", wf.NodeFailed, 1)
			n.Outputs = &wf.Outputs{ExitCode: new("137")}
			n.Message = tc.message + " SENTINEL"
			w.Status.Nodes[n.ID] = n
			p := nativePod(w, n, 137)
			p.Status.Reason = "Evicted"
			cleared := project(t, argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Previous: first.Steps, PreviousNodes: first.Nodes, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}})
			assertEvictionRawAbsent(t, cleared)
			if !reflect.DeepEqual(withoutCapturedEvidence(cleared.Steps[0].Diagnostic), withoutCapturedEvidence(first.Steps[0].Diagnostic)) {
				t.Fatal("cleared message erased eviction", cleared.Steps[0])
			}
			for _, nodesGone := range []bool{false, true} {
				if nodesGone {
					w.Status.Nodes = nil
				}
				next := project(t, argojob.Projection{Workflow: w, Previous: first.Steps, PreviousNodes: first.Nodes, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}})
				assertEvictionRawAbsent(t, next)
				if !reflect.DeepEqual(withoutCapturedEvidence(next.Steps[0].Diagnostic), withoutCapturedEvidence(first.Steps[0].Diagnostic)) || next.Steps[0].DisplayReason != tc.reason {
					t.Fatalf("Pod GC erased eviction: %+v", next.Steps[0])
				}
			}
		})
	}
}

func TestEvictionRequiresPodStatusReason(t *testing.T) {
	t.Parallel()
	w := nativeWorkflow()
	w.Status.Phase = wf.WorkflowFailed
	n := nativeNode("one", ".build", wf.NodeFailed, 1)
	w.Status.Nodes[n.ID] = n
	p := nativePod(w, n, 7)
	p.Status.Message = evictionCases()[0].message
	out := project(t, argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}})
	if out.Steps[0].DisplayReason != "exited with code 7" {
		t.Fatal("message alone supplied eviction", out.Steps)
	}
}

func assertEvictionRawAbsent(t *testing.T, out argojob.Observation) {
	t.Helper()
	body, err := json.Marshal(withoutFailureEvidence(out))
	compositionOK(t, err)
	if strings.Contains(string(body), "SENTINEL") || out.Steps[0].Detail != "Pod was evicted." {
		t.Fatalf("raw eviction returned after Pod GC: %s", body)
	}
}

// Classification and ordinary detail remain independent of captured raw evidence.
func withoutCapturedEvidence(d *stepmodel.NativeDiagnostic) *stepmodel.NativeDiagnostic {
	d = d.Clone()
	if d != nil {
		d.Evidence = ""
		d.FailureFacts = nil
	}
	return d
}
func withoutFailureEvidence(o argojob.Observation) argojob.Observation {
	o.Steps = (stepmodel.RunSummary{Steps: o.Steps}).Clone().Steps
	for i := range o.Steps {
		o.Steps[i].Diagnostic = withoutCapturedEvidence(o.Steps[i].Diagnostic)
	}
	o.Diagnostic = withoutCapturedEvidence(o.Diagnostic)
	return o
}
