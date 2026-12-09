package main

import (
	"encoding/json"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"strings"
	"testing"
	"time"
)

func TestFailureEvidenceEvictionNameCannotGrantDisclosure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ cause, message string }{
		{"emptydir_limit", `Usage of EmptyDir volume "other-tenant-sentinel" exceeds the limit "1Gi".`},
		{"platform_volume_limit", `Usage of EmptyDir volume "oberth-other-tenant-sentinel" exceeds the limit "1Gi".`},
		{"container_storage_limit", `Container other-tenant-sentinel exceeded its local ephemeral storage limit "1Gi".`},
		{"pod_storage_limit", `Pod ephemeral local storage usage exceeds the total limit of containers 1Gi.`},
	} {
		t.Run(tc.cause, func(t *testing.T) { checkCapturedEvictionDisclosure(t, tc.cause, tc.message) })
	}
}

func checkCapturedEvictionDisclosure(t *testing.T, cause, message string) {
	t.Helper()
	reader, run := realServerLogReaderFor(t, starterWorkflow(), "21622162216221622162216221622162")
	projectCapturedEviction(t, reader, run, message)
	svc := failedMainLogService(t, reader)
	upstream, _, _ := strings.Cut(run.Repo, "/")
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "reader", AuthMethod: "cert", Scope: []string{upstream}}}
	got := readCapturedFailure(t, svc, caller, run.ID)
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "other-tenant-sentinel") || strings.Contains(string(body), "1Gi") {
		t.Errorf("value found only in native prose reached scoped run reader: %s", body)
	}
	requireCapturedEvictionFacts(t, got.Steps[0].Diagnostic, cause)
	steps, err := reader.owner.c.store.Steps(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	saved := steps[0].Diagnostic
	if saved == nil || saved.Cause != cause || saved.ResourceLimit != "1Gi" {
		t.Fatal("fixture did not capture parsed eviction values", saved)
	}
	metadata := service.NativeLogMeta(steps[0], logcontract.Meta{})
	if strings.Contains(metadata.Detail, "other-tenant-sentinel") || strings.Contains(metadata.Detail, "1Gi") {
		t.Errorf("value found only in native prose reached log metadata: %q", metadata.Detail)
	}
	caller.Actor.Admin = true
	raw := readCapturedFailure(t, svc, caller, run.ID)
	if !strings.Contains(raw.Steps[0].Detail, message) {
		t.Fatal("admin lost raw capture", raw.Steps[0].Detail)
	}
}

func projectCapturedEviction(t *testing.T, reader serverLogs, run stateport.Run, message string) {
	t.Helper()
	w, n, p := capturedFailurePod()
	in := argojob.Projection{Plan: run.Admission.Plan, Workflow: w, Pods: []*core.Pod{p}}
	phases := []wf.NodePhase{wf.NodePending, wf.NodeRunning, wf.NodeFailed}
	var observation argojob.Observation
	var err error
	for _, phase := range phases {
		n.Phase = phase
		setCapturedEvictionPod(p, phase, message)
		w.Status.Nodes = wf.Nodes{n.ID: n}
		observation, err = argojob.Project(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		in.Previous, in.PreviousNodes = observation.Steps, observation.Nodes
		saveReaderStep(t, reader, run, observation.Steps[0])
	}
	reader.finishCapturedPod(t, run, w, observation)
}

func (reader serverLogs) finishCapturedPod(t *testing.T, run stateport.Run, w *wf.Workflow, out argojob.Observation) {
	t.Helper()
	binding := nativebinding.RunBinding{Workflow: nativebinding.Object{Namespace: w.Namespace, Name: w.Name, UID: string(w.UID)},
		RepositoryID: run.RepositoryID, RunID: run.ID, Revision: sourcecontract.Revision{Repository: run.Repo, Commit: *run.CommitSHA},
		Ref: run.Ref, Trigger: string(run.Origin.Trigger), Identity: run.Admission.Digest, SpecSHA256: run.Admission.SpecDigest}
	db := reader.owner.c.store
	if err := db.BindWorkflow(t.Context(), stateport.Action{Actor: run.Origin.Actor}, binding); err != nil {
		t.Fatal(err)
	}
	current, err := db.Run(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: run.ID, Revision: current.Revision, Status: stepmodel.RunFailed, Diagnostic: out.Diagnostic, Detail: out.Detail}); err != nil {
		t.Fatal(err)
	}
}

func setCapturedEvictionPod(p *core.Pod, phase wf.NodePhase, message string) {
	if phase == wf.NodePending {
		p.Status.Phase = core.PodPending
		p.Status.InitContainerStatuses = []core.ContainerStatus{{Name: "init", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "ContainerCreating"}}}}
		return
	}
	p.Status.InitContainerStatuses = []core.ContainerStatus{
		{Name: "init", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}},
		{Name: "init-artifact-oberth", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}},
	}
	p.Status.Phase = core.PodRunning
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}
	if phase == wf.NodeFailed {
		p.Status.Phase = core.PodFailed
		p.Status.Reason = "Evicted"
		p.Status.Message = message
		p.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 123, Message: "opaque-native-SENTINEL"}}
	}
}

func requireCapturedEvictionFacts(t *testing.T, d *stepmodel.NativeDiagnostic, cause string) {
	t.Helper()
	if d == nil || d.Cause != cause || d.ResourceName != "" || d.ResourceLimit != "" {
		t.Fatalf("fixed diagnosis missing or parsed values disclosed: %+v", d)
	}
	if len(d.FailureFacts) != 1 || d.FailureFacts[0].UID != "pod-uid" || d.FailureFacts[0].ExitCode == nil || *d.FailureFacts[0].ExitCode != 123 {
		t.Fatal("owned Pod exit fact missing", d)
	}
}

func capturedFailurePod() (*wf.Workflow, wf.NodeStatus, *core.Pod) {
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "native", Namespace: "runs", UID: "workflow-uid"}}
	w.Spec.Templates = []wf.Template{{Name: "build", Container: &core.Container{}}}
	n := wf.NodeStatus{ID: "node", Name: "native", TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodePending}
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pod", Namespace: w.Namespace, UID: "pod-uid",
		Labels:          map[string]string{"workflows.argoproj.io/workflow": w.Name},
		Annotations:     map[string]string{"workflows.argoproj.io/node-id": n.ID, "workflows.argoproj.io/node-name": n.Name},
		OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}}}
	return w, n, p
}

func TestFailureEvidenceSchedulerCountsAreNotStructuredFacts(t *testing.T) {
	const count = "654321987654321"
	message := "0/" + count + " nodes are available: " + count + " Insufficient cpu."
	reader, run := realServerLogReaderFor(t, starterWorkflow(), "21622162216221622162216221622162")
	w, n, p := capturedFailurePod()
	n.Phase, n.Message, n.FinishedAt = wf.NodeFailed, "Step exceeded its deadline", meta.NewTime(time.Unix(100, 0))
	w.Status = wf.WorkflowStatus{Phase: wf.WorkflowFailed, Nodes: wf.Nodes{n.ID: n}}
	p.CreationTimestamp = meta.NewTime(time.Unix(1, 0))
	p.Spec.Containers = []core.Container{{Name: "main", Resources: core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse("1")}}}}
	p.Status = core.PodStatus{Phase: core.PodPending, Conditions: []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable", Message: message}}}
	out, err := argojob.Project(t.Context(), argojob.Projection{Plan: run.Admission.Plan, Workflow: w, Pods: []*core.Pod{p}})
	if err != nil {
		t.Fatal(err)
	}
	saveReaderStep(t, reader, run, out.Steps[0])
	reader.finishCapturedPod(t, run, w, out)
	svc := failedMainLogService(t, reader)
	upstream, _, _ := strings.Cut(run.Repo, "/")
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "reader", AuthMethod: "cert", Scope: []string{upstream}}}
	got := readCapturedFailure(t, svc, caller, run.ID)
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), count) {
		t.Fatalf("message-only count crossed scoped projection: %s", body)
	}
	d := got.Steps[0].Diagnostic
	if d == nil || d.ResourceWait == nil || d.ResourceWait.Request != 1000 {
		t.Fatal("owned Pod resource request lost", d)
	}
	metadata := service.NativeLogMeta(out.Steps[0], logcontract.Meta{})
	if strings.Contains(metadata.Detail, count) {
		t.Fatal("message-only count crossed log projection", metadata.Detail)
	}
	caller.Actor.Admin = true
	raw := readCapturedFailure(t, svc, caller, run.ID)
	if !strings.Contains(raw.Steps[0].Detail, message) {
		t.Fatal("admin lost raw scheduler evidence", raw.Steps[0].Detail)
	}
}
