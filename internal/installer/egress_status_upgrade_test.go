package installer_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	networking "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestUpgradeRewritesDriftedAPIEgress(t *testing.T) {
	f, maintenance := maintenanceFixture(t)
	var policy networking.NetworkPolicy
	decodeObject(t, object(t, rendered(t, f.charts.History.Deployed.Values), "NetworkPolicy", "oberth-egress"), &policy)
	if err := f.client.Tracker().Add(&policy); err != nil {
		t.Fatal(err)
	}
	assertEgressDrift(t, f.client, policy.Namespace, false)
	endpoint, err := f.client.DiscoveryV1().EndpointSlices("default").Get(t.Context(), "kubernetes", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	endpoint.Endpoints[0].Addresses = []string{"203.0.113.11"}
	if _, err = f.client.DiscoveryV1().EndpointSlices("default").Update(t.Context(), endpoint, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	assertEgressDrift(t, f.client, policy.Namespace, true)
	plan, err := maintenance.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	request := f.charts.Previews[len(f.charts.Previews)-1]
	decodeObject(t, object(t, rendered(t, request.Values), "NetworkPolicy", "oberth-egress"), &policy)
	if _, err = f.client.NetworkingV1().NetworkPolicies(policy.Namespace).Update(t.Context(), &policy, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	assertEgressDrift(t, f.client, policy.Namespace, false)
}
