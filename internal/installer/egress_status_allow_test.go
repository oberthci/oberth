package installer_test

import (
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
)

func TestRunEgressDriftDistinguishesOperatorInternetAllow(t *testing.T) {
	for _, cidr := range []string{"0.0.0.0/0", "::/0"} {
		for _, internet := range []bool{false, true} {
			t.Run(cidr+map[bool]string{false: " internal", true: " internet"}[internet], func(t *testing.T) {
				allow := []any{map[string]any{"cidr": cidr, "protocol": "TCP", "port": 443}}
				client, policy, endpoint, node := egressStatusClusterAllowed(t, internet, allow)
				node.Status.Addresses = []core.NodeAddress{{Type: core.NodeExternalIP, Address: "198.51.100.11"}, {Type: core.NodeInternalIP, Address: "2001:db8:1::11"}}
				updateEgressStatusCluster(t, client, endpoint, node)
				assertEgressDrift(t, client, policy.Namespace, internet)
			})
		}
	}
}

func TestRunEgressDriftDetectsEmptyInternetExceptions(t *testing.T) {
	for _, cidr := range []string{"0.0.0.0/0", "::/0"} {
		t.Run(cidr, func(t *testing.T) {
			client, policy, _, _ := egressStatusCluster(t, true)
			for i := range policy.Spec.Egress {
				for j := range policy.Spec.Egress[i].To {
					block := policy.Spec.Egress[i].To[j].IPBlock
					if block != nil && block.CIDR == cidr {
						block.Except = nil
					}
				}
			}
			if _, err := client.NetworkingV1().NetworkPolicies(policy.Namespace).Update(t.Context(), policy, meta.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			assertEgressDrift(t, client, policy.Namespace, true)
		})
	}
}
