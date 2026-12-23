package argojob_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
	storage "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func perRunLinkedWorkflow() *wf.Workflow {
	w := fixtureWorkflow("container")
	w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "work"}, Spec: core.PersistentVolumeClaimSpec{StorageClassName: new("node-local"), AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteOnce}, Resources: core.VolumeResourceRequirements{Requests: core.ResourceList{core.ResourceStorage: resource.MustParse("1Gi")}}}}}
	w.Spec.Templates = append(w.Spec.Templates, *w.Spec.Templates[0].DeepCopy())
	w.Spec.Templates[1].Name = "later"
	for i, claim := range []string{"cache", "artifacts"} {
		w.Spec.Volumes = append(w.Spec.Volumes, core.Volume{Name: claim, VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: claim}}})
		w.Spec.Templates[i].Container.VolumeMounts = []core.VolumeMount{{Name: "work", MountPath: "/work"}, {Name: claim, MountPath: "/cache"}}
	}
	w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "pipeline", Steps: []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "first", Template: "build"}}}, {Steps: []wf.WorkflowStep{{Name: "second", Template: "later"}}}}})
	w.Spec.Entrypoint = "pipeline"
	return w
}

func bindPerRunTestVolume(t *testing.T, kube *kubefake.Clientset, claim, node string) {
	t.Helper()
	uid := types.UID(claim + "-uid")
	_, err := kube.CoreV1().PersistentVolumeClaims("ci").Create(t.Context(), &core.PersistentVolumeClaim{ObjectMeta: meta.ObjectMeta{Name: claim, Namespace: "ci", UID: uid}, Spec: core.PersistentVolumeClaimSpec{StorageClassName: new("node-local"), VolumeName: claim + "-volume"}}, meta.CreateOptions{})
	compositionOK(t, err)
	pv := &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: claim + "-volume"}, Spec: core.PersistentVolumeSpec{StorageClassName: "node-local", ClaimRef: &core.ObjectReference{Name: claim, Namespace: "ci", UID: uid}, NodeAffinity: &core.VolumeNodeAffinity{Required: &core.NodeSelector{NodeSelectorTerms: []core.NodeSelectorTerm{{MatchFields: []core.NodeSelectorRequirement{{Key: "metadata.name", Operator: core.NodeSelectorOpIn, Values: []string{node}}}}}}}}}
	_, err = kube.CoreV1().PersistentVolumes().Create(t.Context(), pv, meta.CreateOptions{})
	compositionOK(t, err)
}

func TestWorkspaceBoundPerRunClaimFailsAtFirstSplitObservation(t *testing.T) {
	for _, message := range []string{
		"0/2 nodes are available: 2 node(s) had volume node affinity conflict.",
		"0/2 nodes are available: 2 node(s) had untolerated taint {maintenance: true}.",
	} {
		t.Run(message, func(t *testing.T) { observePerRunSplit(t, message) })
	}
}

func observePerRunSplit(t *testing.T, message string) {
	t.Helper()
	kube := kubefake.NewClientset(&storage.StorageClass{ObjectMeta: meta.ObjectMeta{Name: "node-local"}, Provisioner: "kubernetes.io/no-provisioner", VolumeBindingMode: new(storage.VolumeBindingWaitForFirstConsumer)})
	bindPerRunTestVolume(t, kube, "cache", "small")
	bindPerRunTestVolume(t, kube, "artifacts", "large")
	in := pinnedWorkspace()
	in.Nodes[0].Status.Allocatable = in.Nodes[1].Status.Allocatable
	cache := &boundVolumeCache{Cache: &fake.Cache{}, nodes: in.Nodes}
	native := &fake.Workflows{}
	document, err := json.Marshal(perRunLinkedWorkflow())
	compositionOK(t, err)
	r := armingRequest(t, document)
	c := argojob.Config{Workflows: native, Cache: cache, VolumeClaims: kube.CoreV1().PersistentVolumeClaims("ci"), Volumes: kube.CoreV1().PersistentVolumes(), Now: compositionClock, Accounts: fake.Accounts{Names: map[string]string{r.IdentityRequest.PipelineAccount: "pipeline-uid"}}, CheckReference: func(ctx context.Context, ref admissioncontract.ClusterReference) error {
		_, readErr := kube.StorageV1().StorageClasses().Get(ctx, ref.Name, meta.GetOptions{})
		return readErr
	}}
	hooks := newTestExecutor(t, c).Hooks(nativebinding.Preparation{Repository: r.Repository, File: r.SelectedFile})
	p, err := argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{PVCClaims: map[string]bool{"cache": true, "artifacts": true}}, hooks)
	compositionOK(t, err)

	db := compositionStore(t)
	registerCompositionRepository(t, db, r.Repository)
	request := requestForProgress()
	_, err = db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	c.Runs, c.Progress = db, db
	b, err := newTestExecutor(t, c).Create(t.Context(), p)
	compositionOK(t, err)

	// The first consumer binds the per-run local claim on the cache's node.
	workClaim := native.Object.Name + "-work"
	bindPerRunTestVolume(t, kube, workClaim, "small")
	w := native.Object
	first := nativeNode("first", "[0].first", wf.NodeSucceeded, 1)
	second := nativeNode("second", "[1].second", wf.NodePending, 2)
	first.Name, second.Name = w.Name+"[0].first", w.Name+"[1].second"
	second.TemplateName = "later"
	w.Status.Phase, w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{first.ID: first, second.ID: second}
	pod := nativePod(w, second, 0)
	pod.Status = in.Pods[0].Status
	pod.Status.Conditions[0].Message = message
	pod.Spec.Volumes = []core.Volume{{Name: "work", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: workClaim}}}, {Name: "artifacts", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "artifacts"}}}}
	cache.WorkflowObject, cache.PodObjects = w, []*core.Pod{pod}
	svc := conditionalService(t, db, db)
	c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure, Diagnostic: o.Diagnostic})
	}}
	observer := newTestExecutor(t, c)
	compositionOK(t, observer.RecoverChildrenForTest(t.Context()))
	if !observer.TrackingForTest(b.Workflow.Name) {
		t.Fatal("created run was not recovered")
	}
	observer.ProcessForTest(t.Context(), b.Workflow.Name)
	got, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	steps, err := db.Steps(t.Context(), b.RunID)
	compositionOK(t, err)
	if got.Status != stepmodel.RunFailed || got.DisplayReason != "volumes bound to different nodes" || native.Object.Spec.Shutdown != wf.ShutdownStrategyTerminate || len(steps) != 2 || steps[0].Status != stepmodel.StepPassed || steps[1].Status != stepmodel.StepFailed {
		t.Fatal("split per-run claim kept waiting", got.Status, got.DisplayReason, steps, native.Object.Spec.Shutdown)
	}
	for _, want := range []string{workClaim + "-volume", "artifacts-volume", "small", "large"} {
		if !strings.Contains(got.Detail, want) || !strings.Contains(steps[1].Detail, want) {
			t.Fatal("split refusal lost volume/node", want, got.Detail, steps[1].Detail)
		}
	}
}
