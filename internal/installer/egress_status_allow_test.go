package installer_test

import (
	core "k8s.io/api/core/v1"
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
