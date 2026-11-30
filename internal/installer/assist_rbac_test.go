package installer_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/installer"
	rbacv1 "k8s.io/api/rbac/v1"
)

// Run both with the dormant gate and with the same gate enabled by a build overlay.
func TestAssistExecChartUsesSingleGate(t *testing.T) {
	t.Parallel()
	t.Logf("AssistEnabled=%t", admissioncontract.AssistEnabled)
	for _, override := range []any{nil, true, false} {
		t.Run(fmt.Sprint(override), func(t *testing.T) {
			values := map[string]any{"pipeline": map[string]any{"namespace": "jobs"}}
			if override != nil {
				values["assistEnabled"] = override
			}
			objects := renderedIn(t, values, "frontdoor")
			want := 0
			if admissioncontract.AssistEnabled {
				want = 1
			}
			if grants := assistExecGrants(t, objects); grants != want {
				t.Fatalf("exec grants = %d, want %d", grants, want)
			}
			assertAssistServerBinding(t, objects)
		})
	}
}

func assistExecGrants(t *testing.T, objects []map[string]any) int {
	t.Helper()
	grants := 0
	for _, obj := range objects {
		if obj["kind"] != "Role" && obj["kind"] != "ClusterRole" {
			continue
		}
		var role rbacv1.Role
		decodeObject(t, obj, &role)
		for _, rule := range role.Rules {
			if execResource(rule) {
				grants += assistExecGrant(t, obj["kind"], role, rule)
			}
		}
	}
	return grants
}

func assistExecGrant(t *testing.T, kind any, role rbacv1.Role, rule rbacv1.PolicyRule) int {
	t.Helper()
	want := rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"pods/exec"}, Verbs: []string{"create"}}
	if kind != "Role" || role.Namespace != "jobs" || !reflect.DeepEqual(rule, want) {
		t.Fatal("exec permission escaped the pipeline scope", role)
	}
	switch role.Name {
	case "oberth-controller":
		return 0
	case "oberth-server":
		if !admissioncontract.AssistEnabled {
			t.Fatal("server exec permission escaped the assist gate", role)
		}
		return 1
	default:
		t.Fatal("exec permission escaped the controller and server roles", role)
		return 0
	}
}

func execResource(rule rbacv1.PolicyRule) bool {
	return (slices.Contains(rule.APIGroups, "") || slices.Contains(rule.APIGroups, "*")) &&
		(slices.Contains(rule.Resources, "pods/exec") || slices.Contains(rule.Resources, "*/exec") || slices.Contains(rule.Resources, "pods/*") || slices.Contains(rule.Resources, "*"))
}

func assertAssistServerBinding(t *testing.T, objects []map[string]any) {
	t.Helper()
	bindings := 0
	for _, obj := range objects {
		if obj["kind"] != "RoleBinding" && obj["kind"] != "ClusterRoleBinding" {
			continue
		}
		var binding rbacv1.RoleBinding
		decodeObject(t, obj, &binding)
		if binding.RoleRef.Name != "oberth-server" {
			continue
		}
		bindings++
		if obj["kind"] != "RoleBinding" || binding.Namespace != "jobs" || binding.RoleRef != (rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: "oberth-server"}) || !reflect.DeepEqual(binding.Subjects, []rbacv1.Subject{{Kind: "ServiceAccount", Name: "oberth", Namespace: "frontdoor"}}) {
			t.Fatal("exec identity or binding scope widened", binding)
		}
	}
	if bindings != 1 {
		t.Fatal("server Role must have exactly one binding", bindings)
	}
}

func TestAssistExecGateIsNotAnOperatorChoice(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.choices.Values = map[string]any{"assistEnabled": !admissioncontract.AssistEnabled}
	if plan, err := f.engine.Prepare(t.Context(), f.release, f.choices); err == nil {
		plan.Close()
		t.Fatal("assist gate accepted as an operator choice")
	}
	assertNoInstallWrites(t, f)
}

func TestAssistExecInstallAndUpgradeReview(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.choices.Namespace, f.choices.PipelineNamespace = "frontdoor", "jobs"
	assertAssistPermissionReview(t, prepare(t, f), "jobs", "frontdoor")
	f, maintenance := maintenanceFixture(t)
	plan, err := maintenance.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	assertAssistPermissionReview(t, plan.Plan, "oberth-runs", "oberth")
}

func assertAssistPermissionReview(t *testing.T, plan *installer.Plan, runs, server string) {
	t.Helper()
	want := fmt.Sprintf("Assist permission: create pods/exec in %s for ServiceAccount %s/oberth.", runs, server)
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, review := range []string{strings.Join(plan.Review(), "\n"), string(raw)} {
		if strings.Contains(review, want) != admissioncontract.AssistEnabled || strings.Contains(review, "pods/exec") != admissioncontract.AssistEnabled {
			t.Fatal("review differs from the rendered assist permission", review)
		}
	}
}
