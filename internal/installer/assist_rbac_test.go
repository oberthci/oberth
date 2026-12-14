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

// Operator values cannot override the release gate or widen the exec grant.
func TestAssistExecChartUsesSingleGate(t *testing.T) {
	t.Parallel()
	t.Logf("AssistEnabled=%t", admissioncontract.AssistEnabled)
	for _, override := range []any{nil, true, false} {
		t.Run(fmt.Sprint(override), func(t *testing.T) {
			t.Parallel()
			values := map[string]any{"pipeline": map[string]any{"namespace": "jobs"}}
			if override != nil {
				values["assistEnabled"] = override
			}
			objects := renderedIn(t, values, "frontdoor")
			want := 1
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
	want := fmt.Sprintf("Let %s/oberth exec in %s Pods", server, runs)
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, review := range []string{strings.Join(plan.Review(), "\n"), string(raw)} {
		if strings.Contains(review, want) != admissioncontract.AssistEnabled || strings.Contains(review, " exec in ") != admissioncontract.AssistEnabled {
			t.Fatal("review differs from the rendered assist permission", review)
		}
	}
}

func TestAssistDefaultSettingAndReview(t *testing.T) {
	t.Parallel()
	for _, option := range []any{nil, true, false} {
		t.Run(fmt.Sprint(option), func(t *testing.T) {
			t.Parallel()
			checkAssistDefaultSetting(t, option)
		})
	}
	for _, bad := range []any{"true", 1, nil} {
		if err := compositionRenderError(t, map[string]any{"assist": map[string]any{"default_on": bad}}); err == nil {
			t.Fatal("invalid assist default rendered", bad)
		}
	}
}

func checkAssistDefaultSetting(t *testing.T, option any) {
	t.Helper()
	f := setup(t)
	if option != nil {
		f.choices.Values = map[string]any{"assist": map[string]any{"default_on": option}}
	}
	plan := prepare(t, f)
	on := option != false
	checkAssistDefaultReview(t, plan, on)
	apply(t, f, plan)
	config := serverJSON(t, rendered(t, f.charts.Applies[len(f.charts.Applies)-1].Values))
	if config["assist"].(map[string]any)["default_on"] != on {
		t.Fatal("rendered setting differs", config["assist"])
	}
	saved := prepare(t, f)
	checkAssistDefaultReview(t, saved, on)
}

func checkAssistDefaultReview(t *testing.T, plan *installer.Plan, on bool) {
	t.Helper()
	count := 0
	want := "; holds default off."
	if on {
		want = "; default 1800s holds use run slots."
	}
	for _, line := range plan.Review() {
		if !strings.HasPrefix(line, "Let ") {
			continue
		}
		count++
		if !strings.HasSuffix(line, want) || len(line) > 80 {
			t.Fatal("assist facts exceed the existing permission row", line)
		}
	}
	if (count == 1) != admissioncontract.AssistEnabled || count > 1 {
		t.Fatal("review differs from assist gate", count)
	}
}

func TestDefaultAssistTTLChartBounds(t *testing.T) {
	for _, tc := range []struct {
		ttl, defaultTTL int
		ok              bool
	}{
		{14400, 14400, true}, {14401, 1200, false}, {14401, 14401, false},
		{1200, 180, true}, {60, 60, true}, {1200, 60, true}, {1200, 1200, true},
		{1200, 59, false}, {1200, 0, false}, {1200, 1201, false}, {60, 180, false},
	} {
		values := map[string]any{"assist": map[string]any{"ttl_seconds": tc.ttl, "default_ttl_seconds": tc.defaultTTL}}
		if err := compositionRenderError(t, values); (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
	}
}

func TestShippedAssistTTLAllowsThirtyMinuteFix(t *testing.T) {
	config := serverJSON(t, rendered(t, nil))["assist"].(map[string]any)
	if config["default_ttl_seconds"] != float64(1800) || config["ttl_seconds"] != float64(1800) {
		t.Fatal("shipped fix window is too short", config)
	}
}

func TestNoticeWindowChartDefaultAndBounds(t *testing.T) {
	t.Parallel()
	config := serverJSON(t, rendered(t, nil))["assist"].(map[string]any)
	if config["notice_ttl_seconds"] != float64(300) {
		t.Fatal("shipped notice window", config)
	}
	for _, value := range []any{1, 300, 14400, 0, -1, 14401, 1.5, "300"} {
		t.Run(jsonOf(t, value), func(t *testing.T) {
			t.Parallel()
			seconds, integer := value.(int)
			valid := integer && seconds >= 1 && seconds <= 14400
			values := map[string]any{"assist": map[string]any{"notice_ttl_seconds": value}}
			if err := compositionRenderError(t, values); (err == nil) != valid {
				t.Fatal(value, err)
			}
		})
	}
}
