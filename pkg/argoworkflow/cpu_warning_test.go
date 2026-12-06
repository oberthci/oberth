package argoworkflow

import (
	"context"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"reflect"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

type cpuWarningCase struct {
	request     string
	typical     float64
	known, warn bool
}

func TestCPUAdvisoryMatchesMeasuredContainer(t *testing.T) {
	w := simpleWorkflow()
	w.Spec.Templates[0].Container.Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("200m")}
	other := core.Container{Name: "worker", Image: "example.test/image:1", Resources: core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse("10")}}}
	w.Spec.Templates[0].Sidecars = []wf.UserContainer{{Container: other}}
	w.Spec.Templates[0].InitContainers = []wf.UserContainer{{Container: other}}
	w.Spec.Templates[0].InitContainers[0].Name = "bootstrap"
	hooks := identityHooks()
	hooks.TypicalCPU = func(_ context.Context, names []string) map[string]float64 { return map[string]float64{names[0]: .01} }
	prepared, err := prepareFixture(t.Context(), requestFor(t, w), submitPolicy(), hooks)
	if err != nil {
		t.Fatal(err)
	}
	if len(prepared.View().Findings) != 0 {
		t.Fatal("unmeasured init/sidecar reservation was compared with main CPU", prepared.View().Findings)
	}
}

func TestCPURequestAdvisoryThresholds(t *testing.T) {
	for _, tc := range []cpuWarningCase{
		{"1000m", .08, true, true}, {"1000m", .5, true, false},
		{"1000m", .6, true, false}, {"250m", .01, true, false},
		{"251m", .01, true, true}, {"1000m", 0, false, false},
		{"1000m", 0, true, true}, {"0", .08, true, false},
	} {
		t.Run(tc.request, func(t *testing.T) {
			checkCPUWarning(t, tc)
		})
	}
}

func checkCPUWarning(t *testing.T, tc cpuWarningCase) {
	t.Helper()

	w := simpleWorkflow()
	w.Spec.Templates[0].Container.Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse(tc.request), core.ResourceMemory: resource.MustParse("100Gi")}
	request := requestFor(t, w)
	plain, err := prepareFixture(t.Context(), request, submitPolicy(), identityHooks())
	if err != nil {
		t.Fatal(err)
	}
	hooks := identityHooks()
	hooks.TypicalCPU = func(_ context.Context, names []string) map[string]float64 {
		if len(names) != 1 {
			t.Fatal(names)
		}
		if !tc.known {
			return nil
		}
		return map[string]float64{names[0]: tc.typical}
	}
	got, err := prepareFixture(t.Context(), request, submitPolicy(), hooks)
	if err != nil {
		t.Fatal("advisory refused admission", err)
	}
	checkCPUFinding(t, got.View().Findings, tc)
	if !reflect.DeepEqual(got.View().Workflow, plain.View().Workflow) || !reflect.DeepEqual(got.View().Plan, plain.View().Plan) {
		t.Fatal("advice edited requests or plan")
	}
}

func checkCPUFinding(t *testing.T, findings []admissioncontract.Finding, tc cpuWarningCase) {
	t.Helper()
	if (len(findings) == 1) != tc.warn {
		t.Fatal(findings)
	}
	if tc.warn {
		f := findings[0]
		if !f.Advisory || f.Code != "cpu_request" || len(f.Reason) > 40 || strings.Contains(f.Remedy, "memory") {
			t.Fatal(f)
		}
		if !strings.HasSuffix(f.Remedy, "Lower the CPU request in YAML to typical use if appropriate.") {
			t.Fatal("CPU advice differs from scheduling", f)
		}
		if tc.request == "1000m" && tc.typical == .08 && !strings.Contains(f.Remedy, "CPU request 1000m; typical use 80m") {
			t.Fatal(f)
		}
	}
}
