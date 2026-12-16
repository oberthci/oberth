package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	core "k8s.io/api/core/v1"
	networking "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

func TestReviewEgressAddressAndPortChangeKeepsBothAddresses(t *testing.T) {
	a, kube, endpoint, _ := egressStatusFixture(t)
	endpoint.Endpoints[0].Addresses[0] = "203.0.113.11"
	endpoint.Ports[0].Port = ptr.To(int32(7443))
	if _, err := kube.DiscoveryV1().EndpointSlices("default").Update(t.Context(), endpoint, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	status, err := a.Status(t.Context(), "system_status")
	if err != nil {
		t.Fatal(err)
	}
	assertEgressStatus(t, status, "API", "203.0.113.11")
}

func TestReviewEgressPortOnlyChangeIsNotReady(t *testing.T) {
	a, kube, endpoint, _ := egressStatusFixture(t)
	endpoint.Ports[0].Port = ptr.To(int32(7443))
	if _, err := kube.DiscoveryV1().EndpointSlices("default").Update(t.Context(), endpoint, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	status, err := a.Status(t.Context(), "admin_readiness")
	if err != nil || status.Ready || status.Parts[0].Ready {
		t.Fatal("port mismatch accepted", status, err)
	}
	endpoint.Ports[0].Port = ptr.To(int32(6443))
	if _, err := kube.DiscoveryV1().EndpointSlices("default").Update(t.Context(), endpoint, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	status, err = a.Status(t.Context(), "admin_readiness")
	if err != nil || !status.Ready || status.Detail != "" {
		t.Fatal("restored port did not clear drift", status, err)
	}
}

func TestReviewEgressNodeOnlyChangeKeepsRemedyBound(t *testing.T) {
	a, kube, _, node := egressStatusFixture(t)
	node.Status.Addresses[0].Address = "198.51.100.11"
	if _, err := kube.CoreV1().Nodes().Update(t.Context(), node, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	for i := 12; i <= 14; i++ {
		peer := &core.Node{ObjectMeta: meta.ObjectMeta{Name: fmt.Sprintf("worker-%d", i)}, Status: core.NodeStatus{Addresses: []core.NodeAddress{{Type: core.NodeInternalIP, Address: fmt.Sprintf("198.51.100.%d", i)}}}}
		if _, err := kube.CoreV1().Nodes().Create(t.Context(), peer, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	status, err := a.Status(t.Context(), "system_status")
	if err != nil {
		t.Fatal(err)
	}
	assertBoundedEgressInventory(t, status, []string{"198.51.100.10", "198.51.100.11", "198.51.100.12", "198.51.100.13", "198.51.100.14"})
	if !strings.Contains(status.Parts[0].Remedy, "198.51.100.11") {
		t.Fatal("missing relevant live mismatch", status)
	}
}

func TestReviewEgressDualStackKeepsCompleteAddressesAndCommand(t *testing.T) {
	a, kube, _, node := egressStatusFixture(t)
	old := "2001:db8:1111:2222:3333:4444:5555:aaaa"
	live := "2001:db8:1111:2222:3333:4444:5555:aaab"
	policy, err := kube.NetworkingV1().NetworkPolicies(a.owner.c.config.PipelineNamespace).Get(t.Context(), "oberth-egress", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	policy.Spec.Egress = append(policy.Spec.Egress, networking.NetworkPolicyEgressRule{To: []networking.NetworkPolicyPeer{{IPBlock: &networking.IPBlock{CIDR: "::/0", Except: []string{old + "/128"}}}}})
	if _, err = kube.NetworkingV1().NetworkPolicies(policy.Namespace).Update(t.Context(), policy, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	node.Status.Addresses = append(node.Status.Addresses, core.NodeAddress{Type: core.NodeExternalIP, Address: live})
	if _, err = kube.CoreV1().Nodes().Update(t.Context(), node, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	status, err := a.Status(t.Context(), "system_status")
	if err != nil {
		t.Fatal(err)
	}
	assertBoundedEgressInventory(t, status, []string{old, live, "198.51.100.10", "203.0.113.10"})
	for _, text := range []string{old, live, "oberth upgrade"} {
		if !strings.Contains(status.Parts[0].Remedy, text) {
			t.Fatalf("bounded remedy lost complete %q: %+v", text, status)
		}
	}
}

func assertBoundedEgressInventory(t *testing.T, status apicontract.SystemStatus, addresses []string) {
	t.Helper()
	part := status.Parts[0]
	if status.Ready || part.Ready {
		t.Fatal("drift reported ready", status)
	}
	if len([]rune(part.Remedy)) > 120 || len([]rune(part.DisplayReason)) > 40 || strings.Contains(part.Remedy, "\n") {
		t.Fatal("diagnostic exceeds status bounds", part)
	}
	if !strings.Contains(part.Remedy, "oberth upgrade") {
		t.Fatal("missing complete repair command", part)
	}
	for _, address := range addresses {
		if !strings.Contains(status.Detail, address) {
			t.Fatalf("expanded detail lost %q: %s", address, status.Detail)
		}
	}
}
