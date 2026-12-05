package argoworkflow

import (
	"github.com/oberthci/oberth/internal/admissioncontract"
	"reflect"
	"strings"
	"testing"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestLargeRequestAdvisoryThresholdAndNoSchedulingChanges(t *testing.T) {
	for _, tc := range []struct {
		cpu, memory string
		count       int
	}{
		{"2624m", "4095Mi", 0}, {"2625m", "4Gi", 0}, {"2626m", "4097Mi", 2}, {"3020m", "8Gi", 2},
	} {
		t.Run(tc.cpu, func(t *testing.T) {
			w := simpleWorkflow()
			w.Spec.Templates[0].Container.Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse(tc.cpu), core.ResourceMemory: resource.MustParse(tc.memory)}
			r := requestFor(t, w)
			ordinary, err := prepareFixture(t.Context(), r, submitPolicy(), identityHooks())
			if err != nil {
				t.Fatal(err)
			}
			hooks := identityHooks()
			calls := 0
			hooks.NodeAllocatable = func() core.ResourceList {
				calls++
				return core.ResourceList{core.ResourceCPU: resource.MustParse("10500m"), core.ResourceMemory: resource.MustParse("16Gi")}
			}
			warned, err := prepareFixture(t.Context(), r, submitPolicy(), hooks)
			if err != nil {
				t.Fatal("warning refused admission", err)
			}
			findings := warned.View().Findings
			if len(findings) != tc.count || calls != 1 {
				t.Fatalf("findings=%+v reads=%d", findings, calls)
			}
			checkLargeRequestFindings(t, findings)
			if !reflect.DeepEqual(ordinary.View().Workflow, warned.View().Workflow) || !reflect.DeepEqual(ordinary.View().Plan, warned.View().Plan) {
				t.Fatal("advisory changed scheduling or plan")
			}
		})
	}
}

func TestLargeRequestWarningUsesDefaultsAndNoInventedNode(t *testing.T) {
	w := simpleWorkflow()
	w.Spec.TemplateDefaults = w.Spec.Templates[0].DeepCopy()
	w.Spec.TemplateDefaults.Container.Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("3020m")}
	r := requestFor(t, w)
	r.Mode, r.IdentityRequest.Mode = admissioncontract.ModeInspect, admissioncontract.ModeInspect
	hooks := identityHooks()
	hooks.NodeAllocatable = func() core.ResourceList { return nil }
	p, err := prepareFixture(t.Context(), r, submitPolicy(), hooks)
	if err != nil || len(p.View().Findings) != 0 {
		t.Fatal("missing capacity invented warning", err)
	}
	hooks.NodeAllocatable = func() core.ResourceList { return core.ResourceList{core.ResourceCPU: resource.MustParse("10500m")} }
	p, err = prepareFixture(t.Context(), r, submitPolicy(), hooks)
	if err != nil {
		t.Fatal(err)
	}
	findings := p.View().Findings
	if len(findings) != 1 || !findings[0].Advisory || !strings.Contains(findings[0].Reason, "3020m CPU; 28.8%") {
		t.Fatal(findings)
	}
}

func checkLargeRequestFindings(t *testing.T, findings []admissioncontract.Finding) {
	t.Helper()
	for _, f := range findings {
		if !f.Advisory || f.Code != "large_request" || !strings.Contains(f.Reason, "% of largest node") || f.Remedy != "lower the request or run fewer steps at once" {
			t.Fatal(f)
		}
	}
}
