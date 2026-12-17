package installer_test

import (
	"net/netip"
	"slices"
	"testing"

	discovery "k8s.io/api/discovery/v1"
	networking "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRunEgressDriftUsesOnlyLiveExceptions(t *testing.T) {
	for _, target := range []string{"nodes", "API"} {
		for _, address := range []string{"10.128.0.57", "fd00::57"} {
			t.Run(target+"/"+address, func(t *testing.T) {
				checkEgressLiveExceptions(t, target, address)
			})
		}
	}
}

func checkEgressLiveExceptions(t *testing.T, target, address string) {
	t.Helper()
	client, policy, endpoint, node := egressStatusCluster(t, true)
	if target == "API" {
		setEgressStatusPolicyRanges(policy, address)
		endpoint.Endpoints[0].Addresses = []string{address}
		endpoint.AddressType = discovery.AddressTypeIPv6
		if netip.MustParseAddr(address).Is4() {
			endpoint.AddressType = discovery.AddressTypeIPv4
		}
	} else {
		node.Status.Addresses[0].Address = address
	}
	updateEgressStatusCluster(t, client, endpoint, node)
	prefix := "10.0.0.0/8"
	if address == "fd00::57" {
		prefix = "fc00::/7"
	}
	for _, removed := range []bool{false, true, false} {
		setLiveException(policy, prefix, removed)
		if _, err := client.NetworkingV1().NetworkPolicies(policy.Namespace).Update(t.Context(), policy, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		assertEgressDrift(t, client, policy.Namespace, removed)
	}
}

func setLiveException(policy *networking.NetworkPolicy, prefix string, removed bool) {
	for i := range policy.Spec.Egress {
		for j := range policy.Spec.Egress[i].To {
			block := policy.Spec.Egress[i].To[j].IPBlock
			if block == nil || (block.CIDR != "0.0.0.0/0" && block.CIDR != "::/0") {
				continue
			}
			if removed {
				block.Except = slices.DeleteFunc(block.Except, func(s string) bool { return s == prefix })
			} else if netip.MustParsePrefix(block.CIDR).Addr().Is4() == netip.MustParsePrefix(prefix).Addr().Is4() && !slices.Contains(block.Except, prefix) {
				block.Except = append(block.Except, prefix)
			}
		}
	}
}
