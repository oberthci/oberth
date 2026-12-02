package argoworkflow

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

type priorityCase struct {
	class    string
	priority int32
	want     int
}

func TestNativePrioritiesAreAdvisoryAndNeverRewriteSerialWork(t *testing.T) {
	for _, mode := range []admissioncontract.Mode{admissioncontract.ModeInspect, admissioncontract.ModeSubmit} {
		for _, tc := range []priorityCase{
			{"oberth-run-oberth-release", 30, 0}, {"oberth-run-oberth-promotion", 20, 0},
			{"oberth-run-oberth-qualification", 10, 0}, {"oberth-run-oberth-lint", 0, 0},
			{"oberth-run-oberth-release", 0, 1}, {"custom", 17, 1}, {"", 30, 1},
			{"oberth-control-oberth", 0, 0}, {"oberth-control-elsewhere", 0, 1},
			{"oberth-control-custom", 17, 1},
		} {
			t.Run(string(mode)+"/"+tc.class, func(t *testing.T) { checkNativePriority(t, mode, tc) })
		}
	}
}

func TestControlPriorityWithoutInstallationIsUnmanaged(t *testing.T) {
	g := graph{}
	g.runPriority("oberth-control-", nil, "spec.podPriorityClassName", false)
	assertPriorityFindings(t, g.findings, 1)
}

func checkNativePriority(t *testing.T, mode admissioncontract.Mode, tc priorityCase) {
	t.Helper()
	w := simpleWorkflow()
	serial := int64(1)
	w.Spec.Priority, w.Spec.PodPriorityClassName, w.Spec.Parallelism = &tc.priority, tc.class, &serial
	w.Spec.Templates[0].PriorityClassName = "oberth-run-oberth-lint"
	r := requestFor(t, w)
	r.Mode, r.IdentityRequest.Mode = mode, mode
	prepared, err := Prepare(t.Context(), r, Policy{ServerNamespace: "oberth"}, identityHooks())
	if err != nil || prepared == nil {
		t.Fatal("native priority refused admission", mode, tc, err)
	}
	view := prepared.View()
	if !reflect.DeepEqual(w.Spec.Priority, view.Workflow.Spec.Priority) || view.Workflow.Spec.PodPriorityClassName != tc.class || *view.Workflow.Spec.Parallelism != 1 || view.Workflow.Spec.Templates[0].PriorityClassName != "oberth-run-oberth-lint" {
		t.Fatal("native ordering rewrote authored priority or serialization")
	}
	assertPriorityFindings(t, view.Findings, tc.want)
}

func assertPriorityFindings(t *testing.T, findings []admissioncontract.Finding, want int) {
	t.Helper()
	if len(findings) != want {
		t.Fatal("priority advisory count", want, findings)
	}
	for _, f := range findings {
		if !f.Advisory || f.Code != "native_priority" || len(f.Reason) > 40 || len(f.Remedy) > 120 {
			t.Fatal("priority diagnostic is not bounded advisory", f)
		}
	}
}

func TestPriorityAdvisoriesUseMergedNativeDefaults(t *testing.T) {
	w := simpleWorkflow()
	r := requestFor(t, w)
	raw := json.RawMessage(`{"spec":{"priority":30,"podPriorityClassName":"oberth-run-oberth-release"}}`)
	canonical, err := sourcecontract.CanonicalJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	r.Defaults = runtimeconfig.WorkflowDefaultsSnapshot{WorkflowDefaults: raw, Digest: sourcecontract.Digest(canonical)}
	p, err := Prepare(t.Context(), r, Policy{ServerNamespace: "oberth"}, identityHooks())
	if err != nil || p == nil {
		t.Fatal(err)
	}
	if len(p.View().Findings) != 0 || *p.View().Workflow.Spec.Priority != 30 || p.View().Workflow.Spec.PodPriorityClassName != "oberth-run-oberth-release" {
		t.Fatal("native priority defaults lost or inspected before merging", p.View())
	}
}

func installationPriorityDefaults(t *testing.T, namespace string) runtimeconfig.WorkflowDefaultsSnapshot {
	t.Helper()
	raw := json.RawMessage(`{"spec":{"priority":0,"podPriorityClassName":"oberth-run-` + namespace + `-lint"}}`)
	canonical, err := sourcecontract.CanonicalJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	return runtimeconfig.WorkflowDefaultsSnapshot{WorkflowDefaults: raw, Digest: sourcecontract.Digest(canonical)}
}

func TestRunTierAliasesResolveBeforeSealing(t *testing.T) {
	for _, mode := range []admissioncontract.Mode{admissioncontract.ModeInspect, admissioncontract.ModeSubmit} {
		for _, namespace := range []string{"oberth", "second"} {
			for _, tc := range []priorityCase{
				{"release", 30, 0}, {"promotion", 20, 0}, {"qualification", 10, 0}, {"lint", 0, 0}, {"release", 10, 1},
			} {
				t.Run(string(mode)+"/"+namespace+"/"+tc.class, func(t *testing.T) {
					w := simpleWorkflow()
					w.Spec.Priority, w.Spec.PodPriorityClassName, w.Spec.Parallelism = &tc.priority, "oberth-run-"+tc.class, new(int64(1))
					w.Spec.Templates[0].PriorityClassName = "custom-leaf"
					r := requestFor(t, w)
					r.Mode, r.IdentityRequest.Mode = mode, mode
					r.Defaults = installationPriorityDefaults(t, namespace)
					p, err := Prepare(t.Context(), r, Policy{ServerNamespace: namespace}, identityHooks())
					if err != nil || p == nil {
						t.Fatal(err)
					}
					s := p.View().Workflow.Spec
					if s.PodPriorityClassName != "oberth-run-"+namespace+"-"+tc.class || *s.Priority != tc.priority || *s.Parallelism != 1 || s.Templates[0].PriorityClassName != "custom-leaf" {
						t.Fatal("resolved priority or authored native fields differ", s)
					}
					assertPriorityFindings(t, p.View().Findings, tc.want+1) // custom leaf stays advisory.
				})
			}
		}
	}
}

func TestRunTierAliasNeedsInstallationNamespace(t *testing.T) {
	w := simpleWorkflow()
	w.Spec.PodPriorityClassName = "oberth-run-release"
	if _, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks()); err == nil {
		t.Fatal("submitted an unresolved installation alias")
	}
}
