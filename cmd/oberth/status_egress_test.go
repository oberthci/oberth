package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	networking "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func TestSystemStatusReadsEgressAddressChanges(t *testing.T) {
	a, kube, endpoint, node := egressStatusFixture(t)
	for _, change := range []struct{ api, node, want string }{
		{"203.0.113.10", "198.51.100.10", ""},
		{"203.0.113.11", "198.51.100.10", "API"},
		{"203.0.113.10", "198.51.100.11", "nodes"},
		{"203.0.113.10", "198.51.100.10", ""},
	} {
		endpoint.Endpoints[0].Addresses[0] = change.api
		node.Status.Addresses[0].Address = change.node
		if _, err := kube.DiscoveryV1().EndpointSlices("default").Update(t.Context(), endpoint, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := kube.CoreV1().Nodes().Update(t.Context(), node, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		kube.ClearActions()
		for _, action := range []string{"system_status", "admin_readiness"} {
			status, err := a.Status(t.Context(), action)
			if err != nil {
				t.Fatal(err)
			}
			live := change.api
			if change.want == "nodes" {
				live = change.node
			}
			assertEgressStatus(t, status, change.want, live)
		}
		for _, action := range kube.Actions() {
			if action.GetVerb() != "get" && action.GetVerb() != "list" {
				t.Fatal("status wrote to cluster", action)
			}
		}
	}
}

func egressStatusFixture(t *testing.T) (serverAdministration, *fake.Clientset, *discovery.EndpointSlice, *core.Node) {
	t.Helper()
	c := testComposition(t)
	c.lifecycle = newLifecycle(t.Context(), []Part{{Name: "cluster"}})
	t.Cleanup(c.lifecycle.cancel)
	if err := c.lifecycle.start(); err != nil {
		t.Fatal(err)
	}
	c.health.setStarted(true)
	c.health.success = c.clock.Now()
	c.health.watch = func() bool { return true }
	policy := &networking.NetworkPolicy{ObjectMeta: meta.ObjectMeta{Name: "oberth-egress", Namespace: c.config.PipelineNamespace}, Spec: networking.NetworkPolicySpec{Egress: []networking.NetworkPolicyEgressRule{
		{To: []networking.NetworkPolicyPeer{{IPBlock: &networking.IPBlock{CIDR: "203.0.113.10/32"}}}, Ports: []networking.NetworkPolicyPort{{Protocol: ptr.To(core.ProtocolTCP), Port: ptr.To(intstr.FromInt32(6443))}}},
		{To: []networking.NetworkPolicyPeer{{IPBlock: &networking.IPBlock{CIDR: "0.0.0.0/0", Except: []string{"203.0.113.10/32", "198.51.100.10/32", "192.168.0.0/16"}}}}},
	}}}
	endpoint := &discovery.EndpointSlice{ObjectMeta: meta.ObjectMeta{Name: "kubernetes", Namespace: "default", Labels: map[string]string{"kubernetes.io/service-name": "kubernetes"}}, AddressType: discovery.AddressTypeIPv4, Ports: []discovery.EndpointPort{{Port: ptr.To(int32(6443))}}, Endpoints: []discovery.Endpoint{{Addresses: []string{"203.0.113.10"}}}}
	node := &core.Node{ObjectMeta: meta.ObjectMeta{Name: "worker"}, Status: core.NodeStatus{Addresses: []core.NodeAddress{{Type: core.NodeInternalIP, Address: "198.51.100.10"}}}}
	kube := fake.NewClientset(policy, endpoint, node)
	return serverAdministration{&serverOwners{c: c, cluster: clusterClients{Kube: kube}}}, kube, endpoint, node
}

func TestSystemStatusEgressInspectionFailures(t *testing.T) {
	for _, resource := range []string{"networkpolicies", "endpointslices", "nodes"} {
		t.Run(resource, func(t *testing.T) {
			a, kube, _, _ := egressStatusFixture(t)
			kube.PrependReactor("*", resource, func(ktesting.Action) (bool, runtime.Object, error) {
				return true, nil, errors.New("PRIVATE-INVENTORY-DETAIL")
			})
			status, err := a.Status(t.Context(), "admin_readiness")
			if err != nil || status.Ready || status.Parts[0].DisplayReason != "run egress inspection unavailable" {
				t.Fatal("unread inventory reported ready", status, err)
			}
			if strings.Contains(status.Parts[0].Remedy, "PRIVATE") || !strings.Contains(status.Parts[0].Remedy, "oberth upgrade") {
				t.Fatal("invalid read failure remedy", status)
			}
		})
	}
}

func TestSystemStatusEgressKeepsDisconnectedWatchReason(t *testing.T) {
	a, kube, _, _ := egressStatusFixture(t)
	a.owner.c.health.watch = func() bool { return false }
	kube.ClearActions()
	status, err := a.Status(t.Context(), "admin_readiness")
	if err != nil || status.Ready || status.Parts[0].DisplayReason != "watch disconnected" || len(kube.Actions()) != 0 {
		t.Fatal("egress hid watch state or probed before readiness", status, err)
	}
}

func TestCLIStatusShowsLiveEgressRemedy(t *testing.T) {
	a, kube, endpoint, _ := egressStatusFixture(t)
	endpoint.Endpoints[0].Addresses[0] = "203.0.113.11"
	if _, err := kube.DiscoveryV1().EndpointSlices("default").Update(t.Context(), endpoint, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	bindings := apifake.Bindings()
	bindings.SystemStatus.Handler = &apifake.Handler[apicontract.SystemStatusArgs, apicontract.SystemStatus]{Run: func(ctx context.Context) (apicontract.SystemStatus, error) {
		return a.Status(ctx, "system_status")
	}}
	app, out, diagnostic := fixture(t, bindings)
	if code := app.run(t.Context(), []string{"system", "status"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"cluster", "run egress addresses changed", "203.0.113.10", "203.0.113.11", "oberth upgrade"} {
		if !strings.Contains(text, want) {
			t.Fatalf("CLI lost %q: %s", want, text)
		}
	}
}

func assertEgressStatus(t *testing.T, status apicontract.SystemStatus, want, live string) {
	t.Helper()
	part := status.Parts[0]
	if status.Ready != (want == "") || part.Ready != (want == "") {
		t.Fatalf("egress drift readiness: want %q, got %+v", want, status)
	}
	if want == "" {
		if part.Remedy != "" {
			t.Fatal("stale remedy", part)
		}
		return
	}
	old := "203.0.113.10"
	if want == "nodes" {
		old = "198.51.100.10"
	}
	for _, text := range []string{want, old, live, "oberth upgrade"} {
		if !strings.Contains(part.Remedy, text) {
			t.Fatalf("missing %q in %+v", text, part)
		}
	}
	if len(part.DisplayReason) > 40 || len([]rune(part.Remedy)) > 120 || strings.Contains(part.Remedy, "\n") {
		t.Fatal("egress reason does not fit existing status shape", part)
	}
}
