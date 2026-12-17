package installer_test

import (
	"net/netip"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	networking "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// A node that joins with a private address is already inside the policy's
// static 10.0.0.0/8 exception: run pods cannot reach it through the internet rule.
func TestGatePrivateNodeJoinIsNotDrift(t *testing.T) {
	client, policy, _, _ := egressStatusCluster(t, true)
	joined := &core.Node{ObjectMeta: meta.ObjectMeta{Name: "autoscaled"}, Status: core.NodeStatus{Addresses: []core.NodeAddress{{Type: core.NodeInternalIP, Address: "10.128.0.57"}}}}
	if _, err := client.CoreV1().Nodes().Create(t.Context(), joined, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	drift, err := installer.RunEgressDrift(t.Context(), client, policy.Namespace)
	t.Logf("remedy=%q detail=%q err=%v", drift.Remedy, drift.Detail, err)
	if drift.Remedy != "" {
		t.Fatal("covered private node address reported as drift")
	}
}

func TestRunEgressDriftContainsPolicyRanges(t *testing.T) {
	for _, target := range []string{"nodes", "API"} {
		for _, address := range []string{"169.254.1.57", "10.128.0.57", "172.20.0.57", "192.168.1.57", "100.64.1.57", "fe80::57", "fd00::57", "198.51.100.57", "2001:db8:1::57", "192.0.2.57", "2001:db8:2::57"} {
			t.Run(target+"/"+address, func(t *testing.T) {
				client, policy, endpoint, node := egressStatusCluster(t, true)
				var apiAddress string
				if target == "API" {
					apiAddress = address
					endpoint.Endpoints[0].Addresses = []string{address}
					endpoint.AddressType = discovery.AddressTypeIPv6
					if netip.MustParseAddr(address).Is4() {
						endpoint.AddressType = discovery.AddressTypeIPv4
					}
				} else {
					node.Status.Addresses[0].Address = address
				}
				setEgressStatusPolicyRanges(policy, apiAddress)
				if _, err := client.NetworkingV1().NetworkPolicies(policy.Namespace).Update(t.Context(), policy, meta.UpdateOptions{}); err != nil {
					t.Fatal(err)
				}
				updateEgressStatusCluster(t, client, endpoint, node)
				client.ClearActions()
				assertEgressDrift(t, client, policy.Namespace, address == "192.0.2.57" || address == "2001:db8:2::57")
				assertEgressReads(t, client)
			})
		}
	}
}

func setEgressStatusPolicyRanges(policy *networking.NetworkPolicy, apiAddress string) {
	for i := range policy.Spec.Egress {
		for j := range policy.Spec.Egress[i].To {
			block := policy.Spec.Egress[i].To[j].IPBlock
			if block == nil {
				continue
			}
			switch block.CIDR {
			case "0.0.0.0/0":
				block.Except = append(block.Except, "198.51.100.0/24")
			case "::/0":
				block.Except = append(block.Except, "2001:db8:1::/64")
			case "2001:db8::10/128":
				if apiAddress != "" {
					ip := netip.MustParseAddr(apiAddress)
					block.CIDR = netip.PrefixFrom(ip, ip.BitLen()).String()
				}
			}
		}
	}
}
