package argoworkflow

import (
	"reflect"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestRepairTimeUsesEffectiveDeadlinesAndWindows(t *testing.T) {
	for _, tc := range []repairTimeCase{
		{"short", 4799, "2700", 5 * time.Minute, 30 * time.Minute, false, true},
		{"equal", 4800, "2700", 5 * time.Minute, 30 * time.Minute, false, false},
		{"room", 4801, "2700", 5 * time.Minute, 30 * time.Minute, false, false},
		{"run shorter than step", 2000, "2700", 5 * time.Minute, 30 * time.Minute, false, true},
		{"configured notice", 4800, "2700", 6 * time.Minute, 30 * time.Minute, false, true},
		{"configured assist", 4800, "2700", 5 * time.Minute, 31 * time.Minute, false, true},
		{"assist off", 3000, "2700", 0, 0, false, false},
		{"no run deadline", 0, "2700", 5 * time.Minute, 30 * time.Minute, false, false},
		{"no step deadline", 3000, "", 5 * time.Minute, 30 * time.Minute, false, false},
		{"inherited step", 4799, "2700", 5 * time.Minute, 30 * time.Minute, true, true},
		{"runtime step", 3000, "{{workflow.parameters.limit}}", 5 * time.Minute, 30 * time.Minute, false, false},
		{"large step", 9223372036854775807, "9223372036854775806", 5 * time.Minute, 30 * time.Minute, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) { checkRepairTime(t, tc) })
	}
}

type repairTimeCase struct {
	name            string
	run             int64
	step            string
	notice, assist  time.Duration
	inherited, warn bool
}

func checkRepairTime(t *testing.T, tc repairTimeCase) {
	t.Helper()
	w := tc.workflow()
	r := requestFor(t, w)
	plain, err := prepareFixture(t.Context(), r, submitPolicy(), identityHooks())
	if err != nil {
		t.Fatal(err)
	}
	hooks := identityHooks()
	hooks.HoldNoticeTTL, hooks.HoldTTL = tc.notice, tc.assist
	p, err := prepareFixture(t.Context(), r, submitPolicy(), hooks)
	if err != nil {
		t.Fatal("advice refused admission", err)
	}
	findings := p.View().Findings
	want := 0
	if tc.warn {
		want = 1
	}
	if len(findings) != want {
		t.Fatal(findings)
	}
	if tc.warn && (!findings[0].Advisory || findings[0].Code != "repair_time") {
		t.Fatal(findings)
	}
	if !reflect.DeepEqual(p.View().Workflow, plain.View().Workflow) || !reflect.DeepEqual(p.View().Plan, plain.View().Plan) {
		t.Fatal("advice changed execution")
	}
}

func (tc repairTimeCase) workflow() *wf.Workflow {
	w := simpleWorkflow()
	if tc.run != 0 {
		w.Spec.ActiveDeadlineSeconds = new(tc.run)
	}
	if tc.step != "" {
		w.Spec.Templates[0].ActiveDeadlineSeconds = new(intstr.FromString(tc.step))
		if tc.inherited {
			w.Spec.TemplateDefaults = &wf.Template{ActiveDeadlineSeconds: w.Spec.Templates[0].ActiveDeadlineSeconds}
			w.Spec.Templates[0].ActiveDeadlineSeconds = nil
		}
	}
	if tc.name == "runtime step" {
		w.Spec.Arguments.Parameters = []wf.Parameter{{Name: "limit", Value: wf.AnyStringPtr("2700")}}
	}
	// An unused template must not inflate the longest executable step.
	unused := w.Spec.Templates[0].DeepCopy()
	unused.Name = "unused"
	unused.ActiveDeadlineSeconds = new(intstr.FromString("999999"))
	w.Spec.Templates = append(w.Spec.Templates, *unused)
	return w
}
