package installer_test

import (
	"reflect"
	"testing"

	rbac "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

func TestResumeReceiptReadIsNamespaceScoped(t *testing.T) {
	objects := rendered(t, map[string]any{"pipeline": map[string]any{"namespace": "jobs"}})
	var role rbac.Role
	if err := yaml.Unmarshal([]byte(jsonOf(t, object(t, objects, "Role", "oberth-server"))), &role); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rule := range role.Rules {
		for _, resource := range rule.Resources {
			if resource == "workflowtaskresults" {
				if role.Namespace != "jobs" || !reflect.DeepEqual(rule.Verbs, []string{"get"}) || !reflect.DeepEqual(rule.APIGroups, []string{"argoproj.io"}) {
					t.Fatal("receipt permission exceeds namespace read", role)
				}
				found = true
			}
		}
	}
	if !found {
		t.Fatal("server cannot read executor receipt")
	}
}
