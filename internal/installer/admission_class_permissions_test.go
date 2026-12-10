package installer_test

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	rbac "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

func assertRunClassReader(t *testing.T, objects []map[string]any, namespace string, tiers []string) {
	t.Helper()
	name := namespace + "-oberth-run-class-reader"
	if namespace == "oberth" {
		name = "oberth-run-class-reader"
	}
	var role rbac.ClusterRole
	var binding rbac.ClusterRoleBinding
	if err := yaml.Unmarshal([]byte(jsonOf(t, object(t, objects, "ClusterRole", name))), &role); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal([]byte(jsonOf(t, object(t, objects, "ClusterRoleBinding", name))), &binding); err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tier := range tiers {
		names = append(names, "oberth-run-"+namespace+"-"+tier)
	}
	want := []rbac.PolicyRule{{APIGroups: []string{"scheduling.k8s.io"}, Resources: []string{"priorityclasses"}, ResourceNames: names, Verbs: []string{"get"}}}
	if !reflect.DeepEqual(role.Rules, want) {
		t.Fatalf("class reads exceeded installed names: %+v", role.Rules)
	}
	if !reflect.DeepEqual(binding.Subjects, []rbac.Subject{{Kind: "ServiceAccount", Name: "oberth", Namespace: namespace}}) || binding.RoleRef != (rbac.RoleRef{APIGroup: rbac.GroupName, Kind: "ClusterRole", Name: name}) {
		t.Fatal("class read binding escaped the server", binding)
	}
}

func TestAdmissionReadsOnlyNamedInstalledClasses(t *testing.T) {
	assertRunClassReader(t, renderedIn(t, nil, "frontdoor"), "frontdoor", []string{"lint", "promotion", "qualification", "release"})
	values, err := installer.RunPriorityChoices(`{"ordinary":0,"release":10000}`)
	if err != nil {
		t.Fatal(err)
	}
	assertRunClassReader(t, renderedIn(t, values, "frontdoor"), "frontdoor", []string{"ordinary", "release"})
	values, err = installer.RunPriorityChoices(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range renderedIn(t, values, "frontdoor") {
		if o["kind"] == "ClusterRole" || o["kind"] == "ClusterRoleBinding" {
			if o["metadata"].(map[string]any)["name"] == "frontdoor-oberth-run-class-reader" {
				t.Fatal("empty installed classes granted read authority", o)
			}
		}
	}
}
