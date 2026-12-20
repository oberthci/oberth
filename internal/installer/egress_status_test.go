package installer_test

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	networking "k8s.io/api/networking/v1"
	rbac "k8s.io/api/rbac/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func TestRunEgressDriftUsesRenderedPolicy(t *testing.T) {
	for _, internet := range []bool{false, true} {
		t.Run(map[bool]string{false: "internal", true: "internet"}[internet], func(t *testing.T) {
			client, policy, endpoint, node := egressStatusCluster(t, internet)
			for _, change := range []string{"equal", "api", "nodes", "equal"} {
				endpoint.Endpoints[0].Addresses = []string{"2001:db8::10"}
				node.Status.Addresses[0].Address = "198.51.100.10"
				if change == "api" {
					endpoint.Endpoints[0].Addresses[0] = "2001:db8::11"
				}
				if change == "nodes" {
					node.Status.Addresses[0].Address = "198.51.100.11"
				}
				updateEgressStatusCluster(t, client, endpoint, node)
				client.ClearActions()
				want := change == "api" || change == "nodes" && internet
				assertEgressDrift(t, client, policy.Namespace, want)
				assertEgressReads(t, client)
			}
		})
	}
}

func updateEgressStatusCluster(t *testing.T, client *fake.Clientset, endpoint *discovery.EndpointSlice, node *core.Node) {
	t.Helper()
	if _, err := client.DiscoveryV1().EndpointSlices("default").Update(t.Context(), endpoint, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Nodes().Update(t.Context(), node, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func assertEgressDrift(t *testing.T, client *fake.Clientset, namespace string, want bool) {
	t.Helper()
	drift, err := installer.RunEgressDrift(t.Context(), client, namespace)
	remedy := drift.Remedy
	if err != nil || (remedy != "") != want {
		t.Fatalf("want drift=%v: remedy=%q err=%v", want, remedy, err)
	}
	if want && (!strings.Contains(remedy, "oberth upgrade") || strings.Contains(remedy, "\n")) {
		t.Fatal("invalid remedy", remedy)
	}
}

//nolint:gochecknoglobals // Cluster cases edit their own copy of the rendered policy.
var egressStatusPolicies = struct {
	sync.Mutex
	policies map[bool]*networking.NetworkPolicy
}{policies: make(map[bool]*networking.NetworkPolicy)}

func egressStatusCluster(t *testing.T, internet bool) (*fake.Clientset, *networking.NetworkPolicy, *discovery.EndpointSlice, *core.Node) {
	t.Helper()
	return egressStatusClusterWithPolicy(defaultEgressStatusPolicy(t, internet).DeepCopy())
}

func defaultEgressStatusPolicy(t *testing.T, internet bool) *networking.NetworkPolicy {
	t.Helper()
	egressStatusPolicies.Lock()
	defer egressStatusPolicies.Unlock()
	policy := egressStatusPolicies.policies[internet]
	if policy == nil {
		policy = egressStatusPolicy(t, internet, nil)
		egressStatusPolicies.policies[internet] = policy
	}
	return policy
}

func egressStatusClusterAllowed(t *testing.T, internet bool, allow []any) (*fake.Clientset, *networking.NetworkPolicy, *discovery.EndpointSlice, *core.Node) {
	t.Helper()
	return egressStatusClusterWithPolicy(egressStatusPolicy(t, internet, allow))
}

func egressStatusPolicy(t *testing.T, internet bool, allow []any) *networking.NetworkPolicy {
	t.Helper()
	values := networkValues(true)
	values["policies"] = map[string]any{"internet": internet, "allow": allow}
	values["egressNetwork"] = map[string]any{
		"ipv6":       true,
		"apiServers": []any{map[string]any{"cidr": "203.0.113.10/32", "port": 6443}, map[string]any{"cidr": "2001:db8::10/128", "port": 6443}},
		"ipv4Except": []any{"203.0.113.10/32", "198.51.100.10/32"},
		"ipv6Except": []any{"2001:db8::10/128"},
	}
	var policy networking.NetworkPolicy
	decodeObject(t, object(t, rendered(t, values), "NetworkPolicy", "oberth-egress"), &policy)
	return &policy
}

func egressStatusClusterWithPolicy(policy *networking.NetworkPolicy) (*fake.Clientset, *networking.NetworkPolicy, *discovery.EndpointSlice, *core.Node) {
	endpoint := &discovery.EndpointSlice{ObjectMeta: meta.ObjectMeta{Name: "api-v6", Namespace: "default", Labels: map[string]string{"kubernetes.io/service-name": "kubernetes"}}, AddressType: discovery.AddressTypeIPv6, Ports: []discovery.EndpointPort{{Port: ptr.To(int32(6443))}}, Endpoints: []discovery.Endpoint{{Addresses: []string{"2001:db8::10"}}}}
	ipv4 := endpoint.DeepCopy()
	ipv4.Name, ipv4.AddressType, ipv4.Endpoints[0].Addresses = "api-v4", discovery.AddressTypeIPv4, []string{"203.0.113.10"}
	node := &core.Node{ObjectMeta: meta.ObjectMeta{Name: "worker"}, Status: core.NodeStatus{Addresses: []core.NodeAddress{{Type: core.NodeExternalIP, Address: "198.51.100.10"}}}}
	return fake.NewClientset(policy, endpoint, ipv4, node), policy, endpoint, node
}

func assertEgressReads(t *testing.T, client *fake.Clientset) {
	t.Helper()
	for _, action := range client.Actions() {
		if action.GetVerb() != "get" && action.GetVerb() != "list" {
			t.Fatal("egress inspection wrote", action)
		}
		if action.GetResource().Resource == "endpointslices" {
			list := action.(ktesting.ListAction)
			if action.GetNamespace() != "default" || list.GetListRestrictions().Labels.String() != "kubernetes.io/service-name=kubernetes" {
				t.Fatal("wrong API slice scope", action)
			}
		}
	}
}

func TestRunEgressDriftReadFailuresAndOptOut(t *testing.T) {
	for _, resource := range []string{"networkpolicies", "endpointslices", "nodes"} {
		t.Run(resource, func(t *testing.T) {
			client, policy, _, _ := egressStatusCluster(t, true)
			client.PrependReactor("*", resource, func(ktesting.Action) (bool, runtime.Object, error) { return true, nil, errors.New("inventory denied") })
			if _, err := installer.RunEgressDrift(t.Context(), client, policy.Namespace); err == nil {
				t.Fatal("unread inventory accepted")
			}
			assertEgressReads(t, client)
		})
	}
	client := fake.NewClientset()
	if remedy, err := installer.RunEgressDrift(t.Context(), client, "runs"); remedy.Remedy != "" || remedy.Detail != "" || err != nil {
		t.Fatal("--no-egress is not ready", remedy, err)
	}
	if len(client.Actions()) != 1 {
		t.Fatal("opt out read inventory", client.Actions())
	}
}

func TestRunEgressDriftRequiresNodeIPv6Exception(t *testing.T) {
	client, policy, _, node := egressStatusCluster(t, true)
	node.Status.Addresses = append(node.Status.Addresses, core.NodeAddress{Type: core.NodeInternalIP, Address: "2001:db8:1::10"})
	if _, err := client.CoreV1().Nodes().Update(t.Context(), node, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	assertEgressDrift(t, client, policy.Namespace, true)
	for i := range policy.Spec.Egress {
		for j := range policy.Spec.Egress[i].To {
			block := policy.Spec.Egress[i].To[j].IPBlock
			if block != nil && block.CIDR == "::/0" {
				block.Except = append(block.Except, "2001:db8:1::10/128")
			}
		}
	}
	if _, err := client.NetworkingV1().NetworkPolicies(policy.Namespace).Update(t.Context(), policy, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	assertEgressDrift(t, client, policy.Namespace, false)
}

func TestRunEgressDriftIgnoresDisabledIPv6Internet(t *testing.T) {
	client, policy, _, node := egressStatusCluster(t, true)
	var rules []networking.NetworkPolicyEgressRule
	for _, rule := range policy.Spec.Egress {
		if len(rule.To) == 1 && rule.To[0].IPBlock != nil && rule.To[0].IPBlock.CIDR == "::/0" {
			continue
		}
		rules = append(rules, rule)
	}
	policy.Spec.Egress = rules
	if _, err := client.NetworkingV1().NetworkPolicies(policy.Namespace).Update(t.Context(), policy, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	node.Status.Addresses = append(node.Status.Addresses, core.NodeAddress{Type: core.NodeInternalIP, Address: "2001:db8:1::11"})
	if _, err := client.CoreV1().Nodes().Update(t.Context(), node, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	assertEgressDrift(t, client, policy.Namespace, false)
}

func TestRunEgressDriftDoesNotInventEmptyAPIInventory(t *testing.T) {
	client, policy, _, _ := egressStatusCluster(t, true)
	for _, name := range []string{"api-v4", "api-v6"} {
		if err := client.DiscoveryV1().EndpointSlices("default").Delete(t.Context(), name, meta.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := installer.RunEgressDrift(t.Context(), client, policy.Namespace); err == nil {
		t.Fatal("missing API inventory reported as matching")
	}
}

func TestEgressStatusRBACIsReadOnlyAndScoped(t *testing.T) {
	objects := renderedIn(t, nil, "control")
	var server rbac.Role
	decodeObject(t, object(t, objects, "Role", "oberth-server"), &server)
	want := rbac.PolicyRule{APIGroups: []string{"networking.k8s.io"}, Resources: []string{"networkpolicies"}, ResourceNames: []string{"oberth-egress"}, Verbs: []string{"get"}}
	if !slicesContainRule(server.Rules, want) {
		t.Fatal("missing scoped policy get", server.Rules)
	}
	for _, raw := range objects {
		if raw["kind"] != "Role" {
			continue
		}
		var role rbac.Role
		decodeObject(t, raw, &role)
		if role.Namespace != "default" {
			continue
		}
		want = rbac.PolicyRule{APIGroups: []string{"discovery.k8s.io"}, Resources: []string{"endpointslices"}, Verbs: []string{"list"}}
		if !reflect.DeepEqual(role.Rules, []rbac.PolicyRule{want, {APIGroups: []string{""}, Resources: []string{"endpoints"}, ResourceNames: []string{"kubernetes"}, Verbs: []string{"get"}}}) {
			t.Fatal("excessive API inventory authority", role)
		}
		var binding rbac.RoleBinding
		decodeObject(t, object(t, objects, "RoleBinding", role.Name), &binding)
		if binding.Namespace != "default" || binding.RoleRef.Name != role.Name || !reflect.DeepEqual(binding.Subjects, []rbac.Subject{{Kind: "ServiceAccount", Name: "oberth", Namespace: "control"}}) {
			t.Fatal("wrong API inventory subject", binding)
		}
		return
	}
	t.Fatal("missing EndpointSlice read role")
}

func slicesContainRule(rules []rbac.PolicyRule, want rbac.PolicyRule) bool {
	for _, rule := range rules {
		if reflect.DeepEqual(rule, want) {
			return true
		}
	}
	return false
}
