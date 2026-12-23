//go:build linux

package main

import (
	"encoding/json"
	"strings"
	"testing"

	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
)

func TestComposedWorkspacePlacementUsesBoundVolumes(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(map[bool]string{false: "cache pins first work volume", true: "disjoint bindings refused"}[conflict], func(t *testing.T) {
			f := composeFixture(t, composeBinary(t))
			f.prepareCommit(t)

			f.git.Write(t, ".oberth/build.yaml", f.boundWorkspaceDocument(t, conflict))
			f.git.CommitFile(t, "bound cache workflow")
			f.prepareAdministrator(t)
			cancel, done := f.run(t)
			defer cancel()
			f.checkStarting(t, done)
			f.waitStarted(t, done)
			f.bindClient(t)
			remote := f.administratorClient(t)
			for _, claim := range []string{"cache", "artifacts"} {
				if err := remote.Invoke(t.Context(), "access_allow", apicontract.AccessAllowArgs{Repo: gittest.Repository, Kind: "pvc", Claim: claim, Tier: "ci"}, nil); err != nil {
					t.Fatal(err)
				}
			}
			output, err := f.pushResult(t, "refs/heads/bound", "-o", "oberth.run=1")
			if conflict {
				if err == nil {
					t.Fatal("disjoint volumes admitted", output)
				}
				assertComposedBoundRefusal(t, f, output)
				return
			}
			if err != nil {
				t.Fatal(output, err)
			}
			assertBoundWorkspacePlacement(t, f)
		})
	}
}

func (f *composedFixture) boundWorkspaceDocument(t *testing.T, conflict bool) []byte {
	t.Helper()
	w, err := argoworkflow.Decode([]byte(composedWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "work"}, Spec: core.PersistentVolumeClaimSpec{AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteOnce}, Resources: core.VolumeResourceRequirements{Requests: core.ResourceList{core.ResourceStorage: resource.MustParse("1Gi")}}}}}
	w.Spec.Templates[0].Container.VolumeMounts = []core.VolumeMount{{Name: "work", MountPath: "/workspace"}}
	for _, claim := range []string{"cache", "artifacts"} {
		w.Spec.Volumes = append(w.Spec.Volumes, core.Volume{Name: claim, VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: claim}}})
		w.Spec.Templates[0].Container.VolumeMounts = append(w.Spec.Templates[0].Container.VolumeMounts, core.VolumeMount{Name: claim, MountPath: "/" + claim})
		pin := "node-b"
		if conflict && claim == "artifacts" {
			pin = "node-a"
		}
		f.bindWorkspaceClaim(t, claim, pin)
	}
	for _, name := range []string{"node-a", "node-b"} {
		if _, err = f.kube.CoreV1().Nodes().Create(t.Context(), &core.Node{ObjectMeta: meta.ObjectMeta{Name: name}, Status: core.NodeStatus{Allocatable: core.ResourceList{core.ResourceCPU: resource.MustParse("10"), core.ResourceMemory: resource.MustParse("32Gi")}}}, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (f *composedFixture) bindWorkspaceClaim(t *testing.T, claim, pin string) {
	t.Helper()
	_, err := f.kube.CoreV1().PersistentVolumeClaims(f.config.PipelineNamespace).Create(t.Context(), &core.PersistentVolumeClaim{ObjectMeta: meta.ObjectMeta{Name: claim, Namespace: f.config.PipelineNamespace, UID: "uid-" + types.UID(claim)}, Spec: core.PersistentVolumeClaimSpec{VolumeName: claim + "-volume"}}, meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pv := &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: claim + "-volume"}, Spec: core.PersistentVolumeSpec{ClaimRef: &core.ObjectReference{Name: claim, Namespace: f.config.PipelineNamespace, UID: "uid-" + types.UID(claim)}, NodeAffinity: &core.VolumeNodeAffinity{Required: &core.NodeSelector{NodeSelectorTerms: []core.NodeSelectorTerm{{MatchFields: []core.NodeSelectorRequirement{{Key: "metadata.name", Operator: core.NodeSelectorOpIn, Values: []string{pin}}}}}}}}}
	if _, err = f.kube.CoreV1().PersistentVolumes().Create(t.Context(), pv, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func assertComposedBoundRefusal(t *testing.T, f *composedFixture, output string) {
	t.Helper()
	for _, want := range []string{"bound volumes have no fitting node", "cache-volume", "artifacts-volume", "node-a", "node-b"} {
		if !strings.Contains(output, want) {
			t.Fatal("push lost binding cause", want, output)
		}
	}
	objects, listErr := f.argo.ArgoprojV1alpha1().Workflows(f.config.PipelineNamespace).List(t.Context(), meta.ListOptions{})
	if listErr != nil || len(objects.Items) != 0 {
		t.Fatal("refused placement created native work", objects, listErr)
	}
}

func assertBoundWorkspacePlacement(t *testing.T, f *composedFixture) {
	t.Helper()
	run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
	pod, err := argoutil.ApplyPodSpecPatch(core.PodSpec{}, run.Admission.Workflow.Spec.PodSpecPatch)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"node-a", "node-b"} {
		node, getErr := f.kube.CoreV1().Nodes().Get(t.Context(), name, meta.GetOptions{})
		if getErr != nil {
			t.Fatal(getErr)
		}
		ok, matchErr := nodeaffinity.GetRequiredNodeAffinity(&core.Pod{Spec: *pod}).Match(node)
		if matchErr != nil || ok != (name == "node-b") {
			t.Fatal("run can bind away from cache", name, ok, matchErr)
		}
	}
}
