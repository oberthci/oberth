package argojob

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

type pipelineWorkflow struct{ w *wf.Workflow }

func (*pipelineWorkflow) Create(context.Context, *wf.Workflow, meta.CreateOptions) (*wf.Workflow, error) {
	return nil, fmt.Errorf("retry must not create a Workflow")
}
func (p *pipelineWorkflow) Get(context.Context, string, meta.GetOptions) (*wf.Workflow, error) {
	return p.w.DeepCopy(), nil
}
func (p *pipelineWorkflow) Patch(_ context.Context, q PatchRequest) (*wf.Workflow, error) {
	patch, err := jsonpatch.DecodePatch(q.Body)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(p.w)
	if err != nil {
		return nil, err
	}
	raw, err = patch.Apply(raw)
	if err != nil {
		return nil, err
	}
	var w wf.Workflow
	if err = json.Unmarshal(raw, &w); err != nil {
		return nil, err
	}
	p.w = &w
	return w.DeepCopy(), nil
}

type pipelinePods struct {
	*patchPods
	pod *core.Pod
}

func (p *pipelinePods) Get(context.Context, string, meta.GetOptions) (*core.Pod, error) {
	if p.pod == nil {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "test")
	}
	return p.pod.DeepCopy(), nil
}
func (p *pipelinePods) List(context.Context, meta.ListOptions) (*core.PodList, error) {
	list := &core.PodList{}
	if p.pod != nil {
		list.Items = append(list.Items, *p.pod.DeepCopy())
	}
	return list, nil
}
func (p *pipelinePods) Delete(_ context.Context, name string, o meta.DeleteOptions) error {
	if p.pod == nil {
		return apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}
	if name != p.pod.Name || o.Preconditions == nil || o.Preconditions.UID == nil || *o.Preconditions.UID != p.pod.UID {
		return fmt.Errorf("retry lost Pod identity")
	}
	p.pod = nil
	return nil
}

func preparePipelineResume(t *testing.T, f *patchFixture, h model.LiveHold) (HoldResumeRequest, *pipelineWorkflow) {
	t.Helper()
	w, plan, _ := upstreamGraph()
	w.Namespace = "runs"
	prepareCollection(w)
	f.binding.Workflow.Name = w.Name
	w.Labels = map[string]string{nativebinding.EngineLabel: nativebinding.EngineValue, nativebinding.RunLabel: f.binding.RunID, nativebinding.RepositoryLabel: strconv.FormatInt(f.binding.RepositoryID, 10), nativebinding.CommitLabel: f.binding.Revision.Commit, nativebinding.TriggerLabel: f.binding.Trigger}
	w.Annotations = map[string]string{nativebinding.RunIDAnnotation: f.binding.RunID, nativebinding.RefAnnotation: f.binding.Ref, nativebinding.IdentityAnnotation: f.binding.SpecSHA256}
	w.Spec.Templates[1].Container = &core.Container{Name: "main", Image: "helper:1", Command: []string{"sh", "-c", "exit 7"}}
	if err := wrapHold(t.Context(), nativeLeaf{template: &w.Spec.Templates[1]}, nativebinding.Preparation{HelperImage: "helper:1"}); err != nil {
		t.Fatal(err)
	}
	n := w.Status.Nodes[h.NodeID]
	name := argoutil.GeneratePodName(w.Name, n.Name, n.TemplateName, n.ID, argoutil.GetWorkflowPodNameVersion(w))
	h.PodName = name
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: w.Namespace, Labels: map[string]string{"workflows.argoproj.io/workflow": w.Name}, UID: types.UID(h.PodUID), Annotations: map[string]string{"workflows.argoproj.io/node-id": n.ID, "workflows.argoproj.io/node-name": n.Name}, OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}}, Status: core.PodStatus{Phase: core.PodRunning, ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}}}
	f.pods.runtimes[name] = f.pods.runtimes["test"]
	f.pods.owners[name] = f.pods.owners["test"]
	for i, id := range []string{"setup", "gen", "build", "test", "other"} {
		n := w.Status.Nodes[id]
		n.StartedAt = meta.NewTime(time.Unix(110+int64(i)*10, 0))
		if n.Phase == wf.NodeSucceeded {
			n.FinishedAt = meta.NewTime(n.StartedAt.Add(5 * time.Second))
			n.Outputs = &wf.Outputs{ExitCode: new("0")}
		}
		w.Status.Nodes[id] = n
	}
	native := &pipelineWorkflow{w: w}
	f.e.config.Workflows = native
	f.e.config.Pods = &pipelinePods{patchPods: f.pods, pod: p}
	f.e.config.Progress = f.runs
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Origin.WorkflowName = w.Name
	r.Admission.Workflow = w.DeepCopy()
	r.Admission.Plan = plan
	r.HasAdmission = true
	f.runs.SeedRun(r)
	observed, err := Project(t.Context(), Projection{Plan: plan, Workflow: w})
	if err != nil {
		t.Fatal(err)
	}
	f.runs.SeedNodes(r.ID, observed.Nodes)
	q := HoldResumeRequest{Binding: f.binding, Hold: h, BeforeResume: func(context.Context) (string, error) { return "cycle-1", nil }, BeforeDispatch: func(context.Context) error { return nil }}
	q.FromStep = "gen"
	return q, native
}

func upstreamGraph() (*wf.Workflow, admissioncontract.Plan, model.LiveHold) {
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "pipeline", UID: "native", ResourceVersion: "1"}, Spec: wf.WorkflowSpec{Entrypoint: "pipeline", Templates: []wf.Template{{Name: "pipeline", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "setup", Template: "leaf"}, {Name: "gen", Template: "leaf", Dependencies: []string{"setup"}}, {Name: "build", Template: "leaf", Dependencies: []string{"gen"}}, {Name: "test", Template: "leaf", Dependencies: []string{"build"}}, {Name: "other", Template: "leaf", Dependencies: []string{"setup"}}}}}, {Name: "leaf"}}}, Status: wf.WorkflowStatus{Phase: wf.WorkflowRunning, StartedAt: meta.NewTime(time.Unix(100, 0)), Nodes: wf.Nodes{
		"pipeline": {ID: "pipeline", Name: "pipeline", TemplateName: "pipeline", Type: wf.NodeTypeDAG, Phase: wf.NodeRunning, Children: []string{"setup"}, StartedAt: meta.NewTime(time.Unix(100, 0))},
		"setup":    {ID: "setup", Name: "pipeline.setup", TemplateName: "leaf", BoundaryID: "pipeline", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded, Children: []string{"gen", "other"}},
		"gen":      {ID: "gen", Name: "pipeline.gen", TemplateName: "leaf", BoundaryID: "pipeline", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded, Children: []string{"build"}},
		"build":    {ID: "build", Name: "pipeline.build", TemplateName: "leaf", BoundaryID: "pipeline", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded, Children: []string{"test"}},
		"test":     {ID: "test", Name: "pipeline.test", TemplateName: "leaf", BoundaryID: "pipeline", Type: wf.NodeTypePod, Phase: wf.NodeRunning},
		"other":    {ID: "other", Name: "pipeline.other", TemplateName: "leaf", BoundaryID: "pipeline", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded},
	}}}
	plan := admissioncontract.Plan{Exact: true}
	for _, name := range []string{"setup", "gen", "build", "test", "other"} {
		plan.Entries = append(plan.Entries, admissioncontract.PlanEntry{Path: name, Name: name, HoldArmed: true, HoldEligible: true})
	}
	return w, plan, model.LiveHold{HeldNotice: model.HeldNotice{Step: "test", NodeID: "test"}}
}
