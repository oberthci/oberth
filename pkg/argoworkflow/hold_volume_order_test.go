package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

func TestHoldSharedVolumeUnprovableOrdering(t *testing.T) {
	for _, expression := range []string{"consume && missing", "{{inputs.parameters.order}}", "consume.Invalid", "consume == consume", "consume + consume", "consume[0]", "consume && ("} {
		t.Run(expression, func(t *testing.T) {
			w := artifactProducerWorkflow("env", false)
			producer, consumer, group := &w.Spec.Templates[0], &w.Spec.Templates[1], &w.Spec.Templates[2]
			producer.Outputs.Artifacts = nil
			consumer.Inputs.Artifacts = consumer.Inputs.Artifacts[:1]
			group.DAG.Tasks[1].Dependencies, group.DAG.Tasks[1].Arguments = nil, wf.Arguments{}
			group.DAG.Tasks[0].Depends = expression
			w.Spec.Volumes = []core.Volume{{Name: "shared", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "shared"}}}}
			producer.Container.VolumeMounts = []core.VolumeMount{{Name: "shared", MountPath: "/shared"}}
			consumer.Container.VolumeMounts = producer.Container.VolumeMounts
			plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
			for _, entry := range plan.Entries {
				if entry.Name == "consume" && (entry.HoldEligible || entry.HoldRefusal != holdSecretProducer || !entry.SecretRoute) {
					t.Fatal("unprovable ordering escaped secret volume taint", entry)
				}
			}
		})
	}
}

func TestHoldVolumeDependencyCycleCannotProveOrder(t *testing.T) {
	n := &node{template: &wf.Template{DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{
		{Name: "a", Dependencies: []string{"b"}},
		{Name: "b", Dependencies: []string{"a"}},
	}}}, calls: []*call{{name: "a", dag: true}, {name: "b", dag: true}}}
	if holdVolumeDependencies(n) != nil {
		t.Fatal("cyclic dependencies established strict ordering")
	}
}

func TestHoldVolumeIsolationPreservesInlineLoopFence(t *testing.T) {
	w := holdInvocationWorkflow("dag")
	leaf, group := w.Spec.Templates[0], w.Spec.Templates[1]
	w.Spec.Volumes = []core.Volume{{Name: "shared", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "shared"}}}}
	leaf.Container.VolumeMounts = []core.VolumeMount{{Name: "shared", MountPath: "/shared"}}
	outer := wf.Template{Name: "outer", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{
		{Name: "first", Template: leaf.Name},
		{Name: "second", Template: leaf.Name},
		{Name: "loop", Inline: group.DeepCopy(), WithParam: "[1,2]"},
	}}}
	w.Spec.Entrypoint = outer.Name
	w.Spec.Templates = []wf.Template{leaf, outer}
	plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
	for _, entry := range plan.Entries {
		if entry.Name == "first" || entry.Name == "second" {
			if entry.HoldEligible || entry.HoldRefusal != holdSharedUse {
				t.Fatal("volume isolation bypassed an inline loop's shared-use fence", entry)
			}
		}
	}
}
