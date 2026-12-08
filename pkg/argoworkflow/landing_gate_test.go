package argoworkflow

import (
	"os"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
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
		budget := step.Container.Resources
		if budget.Requests.Cpu().IsZero() || budget.Requests.Memory().IsZero() || budget.Limits.Cpu().IsZero() || budget.Limits.Memory().IsZero() {
			t.Fatal("shard needs explicit requests and limits", task.Name)
		}
		if budget.Limits.Memory().Cmp(resource.MustParse("6G")) >= 0 {
			t.Fatal("shard reaches six GB", task.Name)
		}
	}
	if w.GetTemplateByName("build").DAG.FailFast == nil || *w.GetTemplateByName("build").DAG.FailFast {
		t.Fatal("independent checks must finish after a failure")
	}
}
