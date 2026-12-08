package argoworkflow

import (
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestLandingGateFitsEightBoundedShards(t *testing.T) {
	raw, err := os.ReadFile("../../.oberth/build.yaml")
	if err != nil {
		t.Fatal(err)
	}
	w, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if w.Spec.Parallelism == nil || *w.Spec.Parallelism != 8 {
		t.Fatal("landing gate must run at most eight Pods")
	}
	for _, task := range w.GetTemplateByName("build").DAG.Tasks {
		step, err := defaults.Template(w.Spec.TemplateDefaults, w.GetTemplateByName(task.Template))
		if err != nil {
			t.Fatal(err)
		}
		if step.RetryStrategy != nil || step.Container == nil {
			t.Fatal("landing checks must run without authored retries", task.Name)
		}
		assertLandingResources(t, task.Name, step.Container.Resources)
		assertLandingRepairOrder(t, task.Name, task.Template, task.Depends)
	}
	if w.GetTemplateByName("build").DAG.FailFast == nil || *w.GetTemplateByName("build").DAG.FailFast {
		t.Fatal("independent checks must finish after a failure")
	}
}

func assertLandingRepairOrder(t *testing.T, name, template, depends string) {
	t.Helper()
	switch template {
	case "shard", "auxiliary", "store-check", "ui":
		if !strings.Contains(depends, "lint-and-guards-pass.Succeeded") {
			t.Fatal("repairable checks must follow the secret step", name)
		}
	}
}

func assertLandingResources(t *testing.T, name string, budget core.ResourceRequirements) {
	t.Helper()
	for _, amount := range []*resource.Quantity{budget.Requests.Cpu(), budget.Requests.Memory(), budget.Limits.Cpu(), budget.Limits.Memory()} {
		if amount.IsZero() {
			t.Fatal("shard needs explicit requests and limits", name)
		}
	}
	if budget.Limits.Memory().Cmp(resource.MustParse("6G")) >= 0 {
		t.Fatal("shard reaches six GB", name)
	}
}
