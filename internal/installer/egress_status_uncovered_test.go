package installer_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	core "k8s.io/api/core/v1"
)

func TestRunEgressShortRemedyNamesUncoveredNode(t *testing.T) {
	client, policy, endpoint, node := egressStatusCluster(t, true)
	node.Status.Addresses = []core.NodeAddress{
		{Type: core.NodeInternalIP, Address: "10.128.0.57"},
		{Type: core.NodeExternalIP, Address: "192.0.2.77"},
		{Type: core.NodeExternalIP, Address: "198.51.100.10"},
		{Type: core.NodeInternalIP, Address: "fc00:aaaa:bbbb:cccc:dddd:eeee:ffff:1234"},
	}
	updateEgressStatusCluster(t, client, endpoint, node)
	drift, err := installer.RunEgressDrift(t.Context(), client, policy.Namespace)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(drift.Remedy, "live 192.0.2.77;") || len(drift.Remedy) > 120 || !strings.Contains(drift.Detail, "10.128.0.57") {
		t.Fatalf("short remedy did not identify uncovered node: %+v", drift)
	}
}
