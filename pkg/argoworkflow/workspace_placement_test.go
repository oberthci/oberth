package argoworkflow

import (
	"context"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
	"strings"
	"testing"
)

func placementNode(name, cpu, memory string) *core.Node {
	return &core.Node{ObjectMeta: meta.ObjectMeta{Name: name, Labels: map[string]string{"kubernetes.io/hostname": name}}, Status: core.NodeStatus{Allocatable: core.ResourceList{core.ResourceCPU: resource.MustParse(cpu), core.ResourceMemory: resource.MustParse(memory)}}}
}
func placementWorkflow() *wf.Workflow {
	w := simpleWorkflow()
	w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "work"}, Spec: core.PersistentVolumeClaimSpec{AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteOnce}, Resources: core.VolumeResourceRequirements{Requests: core.ResourceList{core.ResourceStorage: resource.MustParse("1Gi")}}}}}
	w.Spec.Templates[0].Container.Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("100m")}
	w.Spec.Templates[0].Container.VolumeMounts = []core.VolumeMount{{Name: "work", MountPath: "/work"}}
	later := *w.Spec.Templates[0].DeepCopy()
	later.Name = "large"
	later.Container.Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("4"), core.ResourceMemory: resource.MustParse("4672Mi")}
	w.Spec.Templates = append(w.Spec.Templates, later, wf.Template{Name: "pipeline", Steps: []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "small", Template: "main"}}}, {Steps: []wf.WorkflowStep{{Name: "large", Template: "large"}}}}})
	w.Spec.Entrypoint = "pipeline"
	return w
}
func TestWorkspacePlacementFitsLargestStep(t *testing.T) {
	nodes := []*core.Node{placementNode("small", "2", "8Gi"), placementNode("large", "10", "16Gi")}
	w := placementWorkflow()
	// Base behavior: the first small consumer can bind on either node.
	for _, n := range nodes {
		if ok, _ := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{}).Match(n); !ok {
			t.Fatal("base does not reproduce", n.Name)
		}
	}
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return nodes }
	p, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks)
	if err != nil {
		t.Fatal(err)
	}
	pod, err := argoutil.ApplyPodSpecPatch(core.PodSpec{}, p.View().Workflow.Spec.PodSpecPatch)
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range nodes {
		ok, err := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{Spec: *pod}).Match(n)
		if err != nil || ok != (i == 1) {
			t.Fatalf("workspace may bind on %s: fit=%v err=%v patch=%s", n.Name, ok, err, p.View().Workflow.Spec.PodSpecPatch)
		}
	}
}
func TestWorkspacePlacementRefusesCombinedImpossibleRequest(t *testing.T) {
	w := placementWorkflow()
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node {
		return []*core.Node{placementNode("cpu", "10", "2Gi"), placementNode("memory", "2", "16Gi")}
	}
	_, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks)
	if err == nil || !strings.Contains(err.Error(), "no node fits workspace steps") {
		t.Fatal("impossible workspace admitted", err)
	}
}
func TestWorkspacePlacementScopeAndUnavailableEvidence(t *testing.T) {
	for _, claims := range []bool{false, true} {
		t.Run(map[bool]string{false: "without claims", true: "missing nodes"}[claims], func(t *testing.T) {
			w := placementWorkflow()
			if !claims {
				w.Spec.VolumeClaimTemplates = nil
				w.Spec.Templates[0].Container.VolumeMounts = nil
				w.Spec.Templates[1].Container.VolumeMounts = nil
			}
			hooks := identityHooks()
			hooks.PlacementNodes = func() []*core.Node { return nil }
			p, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks)
			if err != nil {
				t.Fatal(err)
			}
			if p.View().Workflow.Spec.Affinity != nil || p.View().Workflow.Spec.PodSpecPatch != "" {
				t.Fatal("claimless workflow changed")
			}
		})
	}
}

func TestWorkspacePlacementIncludesInitSidecarsLimitsAndConstraints(t *testing.T) {
	w := placementWorkflow()
	w.Spec.Templates[1].Container.Resources.Requests = nil
	w.Spec.Templates[1].Container.Resources.Limits = core.ResourceList{core.ResourceCPU: resource.MustParse("4")}
	w.Spec.Templates[1].Sidecars = []wf.UserContainer{{Container: core.Container{Name: "side", Image: "example.test/image:1", Resources: core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse("1")}}}}}
	w.Spec.Templates[0].InitContainers = []wf.UserContainer{{Container: core.Container{Name: "setup", Image: "example.test/image:1", Resources: core.ResourceRequirements{Requests: core.ResourceList{core.ResourceMemory: resource.MustParse("8Gi")}}}}}
	w.Spec.Templates[1].Affinity = &core.Affinity{NodeAffinity: &core.NodeAffinity{RequiredDuringSchedulingIgnoredDuringExecution: &core.NodeSelector{NodeSelectorTerms: []core.NodeSelectorTerm{{MatchExpressions: []core.NodeSelectorRequirement{{Key: "disk", Operator: core.NodeSelectorOpIn, Values: []string{"fast"}}}}}}}}
	nodes := []*core.Node{placementNode("cpu-small", "4", "16Gi"), placementNode("memory-small", "10", "4Gi"), placementNode("wrong-disk", "10", "16Gi"), placementNode("fits", "10", "16Gi")}
	nodes[3].Labels["disk"] = "fast"
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return nodes }
	hooks.TransformNative = func(_ context.Context, w *wf.Workflow, _ admissioncontract.TransformInput) error {
		w.Spec.PodSpecPatch = `{"volumes":[{"name":"token","secret":null}]}`
		return nil
	}
	p, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks)
	if err != nil {
		t.Fatal(err)
	}
	patch := p.View().Workflow.Spec.PodSpecPatch
	if !strings.Contains(patch, `"secret":null`) {
		t.Fatal("delivery patch overwritten", patch)
	}
	pod, err := argoutil.ApplyPodSpecPatch(core.PodSpec{}, patch)
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range nodes {
		ok, err := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{Spec: *pod}).Match(n)
		if err != nil || ok != (i == 3) {
			t.Fatal(n.Name, ok, err)
		}
	}
	delete(nodes[3].Labels, "disk")
	if ok, _ := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{Spec: *pod}).Match(nodes[3]); ok {
		t.Fatal("authored affinity was widened after admission")
	}
}

func TestWorkspacePlacementAlsoConstrainsNamedClaims(t *testing.T) {
	w := placementWorkflow()
	w.Spec.VolumeClaimTemplates = nil
	w.Spec.Volumes = []core.Volume{{Name: "work", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "workspace"}}}}
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return []*core.Node{placementNode("small", "2", "8Gi")} }
	policy := submitPolicy()
	policy.PVCClaims = map[string]bool{"workspace": true}
	if _, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks); err == nil || !strings.Contains(err.Error(), "no node fits workspace steps") {
		t.Fatal("named workspace placement was not checked", err)
	}
	hooks.PlacementNodes = func() []*core.Node { return []*core.Node{placementNode("large", "10", "16Gi")} }
	if _, err := prepareFixture(t.Context(), requestFor(t, w), policy, hooks); err != nil {
		t.Fatal("fitting named claim refused", err)
	}
}

func TestWorkspacePlacementIgnoresUnreachableTemplates(t *testing.T) {
	w := placementWorkflow()
	unused := *w.Spec.Templates[0].DeepCopy()
	unused.Name = "unused"
	unused.Container.Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("1000")}
	unused.NodeSelector = map[string]string{"absent": "node"}
	w.Spec.Templates = append(w.Spec.Templates, unused)
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return []*core.Node{placementNode("large", "10", "16Gi")} }
	if _, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks); err != nil {
		t.Fatal("unreachable template restricted placement", err)
	}
}

func TestWorkspacePlacementRespectsArgoSchedulingPrecedence(t *testing.T) {
	small := map[string]string{"kubernetes.io/hostname": "small"}
	large := map[string]string{"kubernetes.io/hostname": "large"}
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node {
		return []*core.Node{placementNode("small", "2", "8Gi"), placementNode("large", "10", "16Gi")}
	}
	w := placementWorkflow()
	w.Spec.NodeSelector = small
	w.Spec.Templates[0].NodeSelector = large
	w.Spec.Templates[1].NodeSelector = large
	w.Spec.Affinity = &core.Affinity{NodeAffinity: &core.NodeAffinity{RequiredDuringSchedulingIgnoredDuringExecution: &core.NodeSelector{NodeSelectorTerms: []core.NodeSelectorTerm{{MatchFields: []core.NodeSelectorRequirement{{Key: "metadata.name", Operator: core.NodeSelectorOpIn, Values: []string{"small"}}}}}}}}
	w.Spec.Templates[2].Affinity = &core.Affinity{PodAntiAffinity: &core.PodAntiAffinity{}}
	if _, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks); err != nil {
		t.Fatal("overridden workflow constraint rejected", err)
	}
	w.Spec.Templates[1].NodeSelector = nil
	if _, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks); err == nil {
		t.Fatal("inherited workflow constraint lost")
	}
	w.Spec.Templates[2].NodeSelector = large
	if _, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks); err != nil {
		t.Fatal("boundary selector lost", err)
	}
	w.Spec.Templates[2].Affinity = nil
	if _, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks); err == nil {
		t.Fatal("inherited workflow affinity lost")
	}
}

// This reproduces the issue's quantities, not a scheduler simulation: placement
// sees allocatable nodes, while Kubernetes also accounts for other Pods.
func TestWorkspacePlacementAllocatableIsNotFreeCapacity(t *testing.T) {
	nodes := []*core.Node{placementNode("node-a", "4", "8Gi"), placementNode("node-b", "10500m", "16Gi")}
	occupied := &core.Pod{Spec: core.PodSpec{NodeName: "node-a", Containers: []core.Container{{Name: "system", Resources: core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse("2100m")}}}}}}
	w := placementWorkflow()
	hooks := identityHooks()
	hooks.PlacementNodes = func() []*core.Node { return nodes }
	p, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks)
	if err != nil {
		t.Fatal(err)
	}
	pod, err := argoutil.ApplyPodSpecPatch(core.PodSpec{}, p.View().Workflow.Spec.PodSpecPatch)
	if err != nil {
		t.Fatal(err)
	}
	if pod.Affinity == nil {
		t.Fatal("placement restriction missing")
	}
	for _, node := range nodes {
		if ok, err := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{Spec: *pod}).Match(node); !ok || err != nil {
			t.Fatal("equal allocatable must remain eligible", node.Name, err)
		}
	}
	total := occupied.Spec.Containers[0].Resources.Requests[core.ResourceCPU].DeepCopy()
	total.Add(w.Spec.Templates[1].Container.Resources.Requests[core.ResourceCPU])
	if total.Cmp(nodes[0].Status.Allocatable[core.ResourceCPU]) <= 0 {
		t.Fatal("fixture did not reproduce occupied equal-capacity node")
	}
}
