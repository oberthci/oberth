package argojob_test

import (
	"context"
	"encoding/json"
	"errors"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
)

// A fast source-free root Pod can finish before the observer sees it running.
// Its mandatory init registers physical identity before main starts.
func TestDefaultArmedSourceFreeFastPassEvidence(t *testing.T) {
	w := nativeWorkflow()
	w.Status.Phase = wf.WorkflowSucceeded
	w.Spec.Templates[0].InitContainers = []wf.UserContainer{{Container: core.Container{Name: "oberth-pod-evidence", Command: []string{"oberth", "internal-pod-evidence"}}}}
	n := nativeNode(w.Name, "", wf.NodeSucceeded, 1)
	w.Status.Nodes[n.ID] = n
	pod := nativePod(w, n, 0)
	plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "", Name: "probe", HoldArmed: true}}}
	receipt := runlog.InfrastructureReceipt{RunID: "run", WorkflowUID: string(w.UID), NodeID: n.ID, Step: "", PodUID: string(pod.UID), Kind: "pod", Delivered: true}
	out := project(t, argojob.Projection{RunID: "run", Workflow: w, Pods: []*core.Pod{pod}, Plan: plan, Infrastructure: []runlog.InfrastructureReceipt{receipt}})
	if out.Status != stepmodel.RunPassed || len(out.Nodes) != 1 || stateport.ArmedStepExclusion(plan, out.Nodes).Reason != "" {
		t.Fatalf("default-armed source-free exit 0 lost ordinary evidence: status=%s nodes=%+v", out.Status, out.Nodes)
	}
}

func TestDefaultArmedSourceFreeThroughFinish(t *testing.T) {
	for _, mode := range []string{"ordinary", "missing", "unreadable", "replaced", "uncertain", "restarted", "unknown", "inspected", "held"} {
		t.Run(mode, func(t *testing.T) {
			checkDefaultEvidenceFinish(t, mode)
		})
	}
}

func checkDefaultEvidenceFinish(t *testing.T, mode string) {
	t.Helper()
	p := defaultEvidenceAdmission(t)
	s := compositionStore(t)
	registerCompositionRepository(t, s, p.View().Repository)
	request := requestForProgress()
	request.Assist, request.AssistDefault = new(true), true
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &nativefake.Workflows{}
	config := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
	_, err = newTestExecutor(t, config).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode(w.Name, "", wf.NodeSucceeded, 1)
	n.Name = w.Name
	w.Status.Phase, w.Status.Nodes = wf.WorkflowSucceeded, wf.Nodes{n.ID: n}
	pod := nativePod(w, n, 0)
	config.Infrastructure = defaultPodReceipts(t, w, pod, mode)
	if mode == "restarted" {
		n.FailedPodRestarts = 1
		w.Status.Nodes[n.ID] = n
	}
	if mode == "unknown" {
		n.Phase = wf.NodeError
		w.Status.Nodes[n.ID] = n
		pod.Status.ContainerStatuses = nil
	}
	svc := conditionalService(t, s, s)
	r, err := s.Run(t.Context(), p.View().RunID)
	compositionOK(t, err)
	if !r.Origin.AssistDefault || !r.Origin.AssistRequested || !r.Admission.Plan.Entries[0].HoldArmed || r.Origin.HasAssistance() {
		t.Fatal("default offer fixture differs", r.Origin, r.Admission.Plan)
	}
	if mode == "inspected" {
		compositionOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Step: "", NodeID: n.ID, PodUID: string(pod.UID), Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "exec", Generation: 1, NativeUID: r.Origin.NativeUID()}, Revision: r.Revision, Argv: []string{"true"}, TimeoutS: 60}))
	}
	if mode == "held" {
		compositionOK(t, svc.Held(t.Context(), model.HeldNotice{RunID: r.ID, Step: "", NodeID: n.ID, PodUID: string(pod.UID), Generation: 1, HeldSince: compositionClock(), SecondsAfterOpen: 180}))
	}
	config.Cache = &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	config.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		defer cancel()
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
	}}
	err = newTestExecutor(t, config).Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	assertDefaultEvidenceFinish(t, s, p.View().RunID, mode)
}

func defaultPodReceipts(t *testing.T, w *wf.Workflow, pod *core.Pod, mode string) argojob.InfrastructureStore {
	t.Helper()
	live := w.DeepCopy()
	live.Status.Phase = wf.WorkflowRunning
	receipt, err := argojob.DeliveryIdentity(live, pod)
	compositionOK(t, err)
	receipt.Kind, receipt.Delivered = "pod", true
	receipt.StartedAt, receipt.FinishedAt = compositionClock(), compositionClock()
	dir := t.TempDir()
	logs, err := runlog.Open(t.Context(), dir, 4096)
	compositionOK(t, err)
	if mode != "missing" {
		compositionOK(t, logs.RecordInfrastructure(t.Context(), receipt))
	}
	if mode == "replaced" {
		receipt.PodUID = "unobserved-original-pod"
		compositionOK(t, logs.RecordInfrastructure(t.Context(), receipt))
	}
	compositionOK(t, logs.Close())
	logs, err = runlog.Open(t.Context(), dir, 4096)
	compositionOK(t, err)
	t.Cleanup(func() { compositionOK(t, logs.Close()) })
	if mode == "unreadable" {
		return unreadableDeliveries{logs}
	}
	if mode == "uncertain" {
		receipt.FinishedAt = receipt.FinishedAt.Add(time.Second)
		receipt.Delivered = false
		compositionOK(t, os.Chmod(dir, 0500))
		t.Cleanup(func() { compositionOK(t, os.Chmod(dir, 0700)) })
		if logs.RecordInfrastructure(t.Context(), receipt) == nil {
			t.Fatal("receipt write unexpectedly succeeded")
		}
	}
	return logs
}

func assertDefaultEvidenceFinish(t *testing.T, s *store.Store, id, mode string) {
	t.Helper()
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	excluded := mode != "ordinary"
	if r.FinishedAt == nil || r.Origin.HasAssistance() != excluded || r.Origin.Assisted != (mode == "inspected") || (r.Assistance.Count > 0) != (mode == "inspected") {
		t.Fatal("wrong default offer evidence", mode, r.Status, r.Origin, r.Assistance)
	}
	ci := s.ProjectCI(t.Context(), stateport.Action{}, r.ID)
	_, publication := s.Publication(t.Context(), "publication:"+r.ID)
	if (ci != nil) != excluded || (publication != nil) != excluded {
		t.Fatal("CI/publication eligibility differs", ci, publication)
	}
}

func defaultEvidenceAdmission(t *testing.T) *admissioncontract.PreparedAdmission {
	t.Helper()
	return defaultEvidenceAdmissionForRun(t, "default-fast-pass")
}

func defaultEvidenceAdmissionForRun(t *testing.T, id string) *admissioncontract.PreparedAdmission {
	t.Helper()
	r := requestForProgress()
	document, err := json.Marshal(fixtureWorkflow("container"))
	compositionOK(t, err)
	pipeline := account(t, identityname.PipelineCI, "")
	blob := strings.Repeat("b", 40)
	q := admissioncontract.PrepareRequest{Mode: admissioncontract.ModeSubmit, Repository: r.Repo, RunID: id, Ref: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: *r.CommitSHA, Trigger: r.Trigger, SelectedFile: ".oberth/build.yaml", FileBlob: blob, Document: document,
		SourceReceipt:   sourcecontract.Receipt{Version: 1, Revision: sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA}, ObjectSHA: r.ObjectSHA, File: ".oberth/build.yaml", Blob: blob, DocumentDigest: sourcecontract.Digest(document)},
		IdentityRequest: admissioncontract.IdentityRequest{Namespace: "ci", PipelineAccount: pipeline}}
	e := newTestExecutor(t, argojob.Config{Accounts: nativefake.Accounts{Names: map[string]string{pipeline: "pipeline-uid"}}, Pods: &nativefake.Pods{}, SecretStore: runtimeconfig.SecretDelivery{BrokerAddress: "https://source.example", BrokerServerName: "source", BrokerCAPEM: "public-ca"}})
	p, err := argoworkflow.Prepare(t.Context(), q, argoworkflow.Policy{}, e.Hooks(nativebinding.Preparation{Repository: r.Repo, File: q.SelectedFile, Assist: true, AssistOptional: true, HelperImage: "oberth.ci/helper:1"}))
	compositionOK(t, err)
	if len(p.View().Workflow.Spec.Templates[0].Inputs.Artifacts) != 0 {
		t.Fatal("source-free step gained a source download")
	}
	init := p.View().Workflow.Spec.Templates[0].InitContainers
	wantMounts := []core.VolumeMount{
		{Name: "exec-sa-token", MountPath: "/var/run/secrets/kubernetes.io/serviceaccount", ReadOnly: true},
		{Name: "oberth-hold-timing", MountPath: "/oberth-hold-timing"},
	}
	if len(init) != 2 || init[1].Name != "oberth-pod-evidence" || !slices.Equal(init[1].VolumeMounts, wantMounts) {
		t.Fatal("identity init missing or token mount differs", init)
	}
	return p
}
