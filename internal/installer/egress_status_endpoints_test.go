package installer_test

import (
	"errors"
	"github.com/oberthci/oberth/internal/installer"
	"testing"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func coreEgressAPI(t *testing.T, client *fake.Clientset, address string) {
	t.Helper()
	for _, name := range []string{"api-v4", "api-v6"} {
		if err := client.DiscoveryV1().EndpointSlices("default").Delete(t.Context(), name, meta.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	//nolint:staticcheck // Reproduce clusters that expose the API only through core Endpoints.
	endpoint := &core.Endpoints{ObjectMeta: meta.ObjectMeta{Name: "kubernetes", Namespace: "default"}, Subsets: []core.EndpointSubset{{Addresses: []core.EndpointAddress{{IP: address}}, Ports: []core.EndpointPort{{Port: 6443, Protocol: core.ProtocolTCP}}}}}
	if _, err := client.CoreV1().Endpoints("default").Create(t.Context(), endpoint, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	client.ClearActions()
}

func TestRunEgressDriftReadsCoreEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name, address string
		drift         bool
	}{
		{"matching", "203.0.113.10", false}, {"changed", "203.0.113.11", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, policy, _, _ := egressStatusCluster(t, true)
			coreEgressAPI(t, client, tc.address)
			assertEgressDrift(t, client, policy.Namespace, tc.drift)
			assertEgressReads(t, client)
			found := false
			for _, action := range client.Actions() {
				if action.GetResource().Resource == "endpoints" {
					get, ok := action.(ktesting.GetAction)
					if !ok || action.GetNamespace() != "default" || get.GetName() != "kubernetes" {
						t.Fatal("unscoped core API read", action)
					}
					found = true
				}
			}
			if !found {
				t.Fatal("core API inventory was not read")
			}
		})
	}
}

func TestRunEgressDriftCoreEndpointReadFailure(t *testing.T) {
	client, policy, _, _ := egressStatusCluster(t, true)
	coreEgressAPI(t, client, "203.0.113.10")
	client.PrependReactor("get", "endpoints", func(ktesting.Action) (bool, runtime.Object, error) { return true, nil, errors.New("inventory denied") })
	// The fallback must fail closed when its own read is denied.
	if _, err := installer.RunEgressDrift(t.Context(), client, policy.Namespace); err == nil {
		t.Fatal("unread core API accepted")
	}
}
