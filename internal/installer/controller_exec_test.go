package installer_test

import (
	"fmt"
	"reflect"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
)

func TestNativeControllerExecContract(t *testing.T) {
	t.Parallel()
	for _, gate := range []bool{false, true} {
		t.Run(fmt.Sprint(gate), func(t *testing.T) {
			objects := renderedIn(t, map[string]any{
				"assistEnabled": gate,
				"pipeline":      map[string]any{"namespace": "jobs"},
				"argoNative":    map[string]any{"namespaceOverride": "native"},
			}, "frontdoor")
			var role rbacv1.Role
			decodeObject(t, object(t, objects, "Role", "oberth-controller"), &role)
			var grants []rbacv1.PolicyRule
			for _, rule := range role.Rules {
				if execResource(rule) {
					grants = append(grants, rule)
				}
			}
			want := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods/exec"}, Verbs: []string{"create"}}}
			if role.Namespace != "jobs" || !reflect.DeepEqual(grants, want) {
				t.Fatal("controller cannot stop containers with its pipeline exec grant", role)
			}
			var binding rbacv1.RoleBinding
			decodeObject(t, object(t, objects, "RoleBinding", "oberth-controller"), &binding)
			subjects := []rbacv1.Subject{{Kind: "ServiceAccount", Name: "oberth-controller", Namespace: "native"}}
			reference := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}
			if binding.Namespace != "jobs" || binding.RoleRef != reference || !reflect.DeepEqual(binding.Subjects, subjects) {
				t.Fatal("controller exec is not bound to its own account in the pipeline namespace", binding)
			}
		})
	}
}
