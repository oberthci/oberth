package argoworkflow

import (
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHoldDependencySpellingsAgree(t *testing.T) {
	for _, names := range [][]string{{"A"}, {"A", "B"}} {
		explicit := &wf.DAGTask{Dependencies: names}
		expression := names[0]
		if len(names) == 2 {
			expression += " && " + names[1]
		}
		bare := &wf.DAGTask{Depends: expression}
		want, ok := holdSuccessDependencies(explicit)
		got, bareOK := holdSuccessDependencies(bare)
		if !ok || !bareOK || !reflect.DeepEqual(got, want) {
			t.Fatalf("spellings disagree: %v/%v vs %v/%v", got, bareOK, want, ok)
		}
	}
	for _, expression := range []string{"A.Failed", "A.Errored", "A.AnyFailed", "A.AllFailed", "A || B", "A.Succeeded || B.Succeeded", "A && B.Failed", "!A"} {
		if _, ok := holdSuccessDependencies(&wf.DAGTask{Depends: expression}); ok {
			t.Fatalf("unsafe ordering accepted: %s", expression)
		}
	}
}

func TestHoldVolumeOrderingDependencySpellingsAgree(t *testing.T) {
	var plans []admissioncontract.Plan
	for _, bare := range []bool{false, true} {
		w := artifactProducerWorkflow("env", false)
		producer, consumer, group := &w.Spec.Templates[0], &w.Spec.Templates[1], &w.Spec.Templates[2]
		producer.Outputs.Artifacts = nil
		consumer.Inputs.Artifacts = consumer.Inputs.Artifacts[:1]
		group.DAG.Tasks[1].Dependencies, group.DAG.Tasks[1].Arguments = nil, wf.Arguments{}
		if bare {
			group.DAG.Tasks[0].Depends = "consume"
		} else {
			group.DAG.Tasks[0].Dependencies = []string{"consume"}
		}
		w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "shared"}, Spec: core.PersistentVolumeClaimSpec{AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteOnce}, Resources: core.VolumeResourceRequirements{Requests: core.ResourceList{core.ResourceStorage: resource.MustParse("1Gi")}}}}}
		producer.Container.VolumeMounts = []core.VolumeMount{{Name: "shared", MountPath: "/shared"}}
		consumer.Container.VolumeMounts = producer.Container.VolumeMounts
		plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
		for _, entry := range plan.Entries {
			if entry.Name == "consume" && !entry.HoldEligible {
				t.Fatal("proven predecessor refused", bare, entry)
			}
		}
		plans = append(plans, plan)
	}
	if !reflect.DeepEqual(plans[0], plans[1]) {
		t.Fatal("bare depends and dependencies changed hold eligibility", plans)
	}
}
