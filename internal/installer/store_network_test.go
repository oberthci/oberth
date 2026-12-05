package installer_test

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/yaml"
)

func TestBundledStoreIngressSelectorsAndPorts(t *testing.T) {
	t.Parallel()
	for _, namespace := range []string{"oberth", "control"} {
		objects := renderedIn(t, map[string]any{"pipeline": map[string]any{"namespace": "steps"}}, namespace)
		var policy networkingv1.NetworkPolicy
		decodeObject(t, object(t, objects, "NetworkPolicy", "oberth-store-ingress"), &policy)
		var store appsv1.StatefulSet
		decodeObject(t, object(t, objects, "StatefulSet", "oberth-store"), &store)
		if policy.Namespace != namespace || !reflect.DeepEqual(&policy.Spec.PodSelector, store.Spec.Selector) ||
			!selectorMatches(&policy.Spec.PodSelector, store.Spec.Template.Labels) ||
			!reflect.DeepEqual(policy.Spec.PolicyTypes, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}) {
			t.Fatal("ingress must select precisely the actual bundled store", policy.Spec)
		}
		checkStoreIngressPeers(t, policy, objects)
	}
}

func checkStoreIngressPeers(t *testing.T, policy networkingv1.NetworkPolicy, objects []map[string]any) {
	t.Helper()
	if len(policy.Spec.Ingress) != 2 || len(policy.Spec.Ingress[0].From) != 3 || len(policy.Spec.Ingress[1].From) != 1 {
		t.Fatal("store ingress must have only API clients and store peers", policy.Spec.Ingress)
	}
	assertStoreIngressPorts(t, policy.Spec.Ingress[0].Ports, []int32{8200})
	assertStoreIngressPorts(t, policy.Spec.Ingress[1].Ports, []int32{8200, 8201})
	if !reflect.DeepEqual(policy.Spec.Ingress[1].From[0].PodSelector, &policy.Spec.PodSelector) {
		t.Fatal("cluster ports must select only store peers")
	}
	server := serverDeployment(t, objects).Spec.Template.Labels
	var store appsv1.StatefulSet
	decodeObject(t, object(t, objects, "StatefulSet", "oberth-store"), &store)
	var egress networkingv1.NetworkPolicy
	decodeObject(t, object(t, objects, "NetworkPolicy", "oberth-egress"), &egress)
	runPeer := policy.Spec.Ingress[0].From[2]
	if !reflect.DeepEqual(runPeer.PodSelector, &egress.Spec.PodSelector) ||
		runPeer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != egress.Namespace {
		t.Fatal("store clients differ from pipeline.yaml's run scope", runPeer)
	}
	backup := backupSchedulePod(t)
	cases := []struct {
		name, namespace string
		labels          map[string]string
		api, cluster    bool
	}{
		{"server", policy.Namespace, server, true, false},
		{"run", egress.Namespace, map[string]string{"workflows.argoproj.io/workflow": "run"}, true, false},
		{"unlabelled run", egress.Namespace, nil, true, false},
		{"backup", policy.Namespace, backup.Labels, true, false},
		{"store", policy.Namespace, store.Spec.Template.Labels, true, true},
		{"unlabelled neighbour", policy.Namespace, nil, false, false},
		{"controller", policy.Namespace, map[string]string{"app.kubernetes.io/name": "argo-workflows"}, false, false},
		{"other namespace", "other", nil, false, false},
		{"copied server labels", "other", server, false, false},
		{"copied backup labels", "other", backup.Labels, false, false},
		{"copied store labels", "other", store.Spec.Template.Labels, false, false},
		{"different release", policy.Namespace, map[string]string{"app.kubernetes.io/name": "storeNative", "app.kubernetes.io/instance": "other", "component": "server"}, false, false},
	}
	for _, tc := range cases {
		source := networkTarget{namespace: tc.namespace, labels: tc.labels}
		if ingressAllows(policy, source, corev1.ProtocolTCP, 8200) != tc.api ||
			ingressAllows(policy, source, corev1.ProtocolTCP, 8201) != tc.cluster ||
			ingressAllows(policy, source, corev1.ProtocolTCP, 8202) ||
			ingressAllows(policy, source, corev1.ProtocolUDP, 8200) {
			t.Fatal("store ingress grants wrong ports or clients:", tc.name)
		}
	}
}

func assertStoreIngressPorts(t *testing.T, ports []networkingv1.NetworkPolicyPort, expected []int32) {
	t.Helper()
	if len(ports) != len(expected) {
		t.Fatal("store ingress has extra or missing ports", ports)
	}
	for i, port := range ports {
		if port.Protocol == nil || *port.Protocol != corev1.ProtocolTCP || port.Port == nil ||
			*port.Port != intstr.FromInt32(expected[i]) || port.EndPort != nil {
			t.Fatal("store ingress ports differ", ports)
		}
	}
}

func ingressAllows(policy networkingv1.NetworkPolicy, source networkTarget, protocol corev1.Protocol, port int32) bool {
	for _, rule := range policy.Spec.Ingress {
		if !rulePortMatches(rule.Ports, networkTarget{}, protocol, port) {
			continue
		}
		if len(rule.From) == 0 {
			return true
		}
		for _, peer := range rule.From {
			if peerMatches(policy.Namespace, peer, source) {
				return true
			}
		}
	}
	return false
}

func backupSchedulePod(t *testing.T) corev1.PodTemplateSpec {
	t.Helper()
	for _, document := range strings.Split(installer.BackupSchedule, "\n---\n") {
		var cron batchv1.CronJob
		if err := yaml.Unmarshal([]byte(document), &cron); err != nil {
			t.Fatal(err)
		}
		if cron.Kind == "CronJob" {
			if cron.Spec.JobTemplate.Spec.Template.Spec.ServiceAccountName != "oberth-backup" {
				t.Fatal("backup fixture uses the wrong account")
			}
			return cron.Spec.JobTemplate.Spec.Template
		}
	}
	t.Fatal("backup schedule has no CronJob")
	return corev1.PodTemplateSpec{}
}

func TestExternalStoreHasNoStoreIngressPolicy(t *testing.T) {
	t.Parallel()
	objects := rendered(t, map[string]any{"secretStore": map[string]any{"bundled": false}})
	for _, obj := range objects {
		if obj["kind"] == "NetworkPolicy" && obj["metadata"].(map[string]any)["name"] == "oberth-store-ingress" {
			t.Fatal("external store rendered a bundled-store policy")
		}
	}
}

func TestStoreIngressCannotBeDisabledWithRunEgress(t *testing.T) {
	t.Parallel()
	objects := rendered(t, map[string]any{"policies": map[string]any{"egress": false}})
	object(t, objects, "NetworkPolicy", "oberth-store-ingress")
}

func TestUpgradeFrom03029ReviewsOneStorePolicyWithoutStoreRoll(t *testing.T) {
	t.Parallel()
	f, maintenance := maintenanceFixture(t)
	f.charts.History.Deployed.Version = "v0.30.29"
	f.charts.History.Latest = f.charts.History.Deployed
	plan, err := maintenance.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	count := 0
	for _, line := range plan.Plan.Review() {
		if strings.HasPrefix(line, "Store ingress:") {
			count++
			if line != "Store ingress: TCP 8200 server, runs, backup, peers; TCP 8201 peers." {
				t.Fatal("store policy scope is missing from review", line)
			}
		}
	}
	if count != 1 {
		t.Fatal("upgrade must review store ingress exactly once", count)
	}
	after := f.charts.Previews[len(f.charts.Previews)-1]
	// Normalized helm template output from v0.30.29 (9d89d4bcb6ef).
	raw, err := os.ReadFile("testdata/i2048/store-v0.30.29.json")
	if err != nil {
		t.Fatal(err)
	}
	var oldStore map[string]any
	if err = yaml.Unmarshal(raw, &oldStore); err != nil {
		t.Fatal(err)
	}
	newObjects := rendered(t, after.Values)
	newStore := object(t, newObjects, "StatefulSet", "oberth-store")
	if !reflect.DeepEqual(oldStore["spec"], newStore["spec"]) {
		t.Fatal("adding ingress policy would roll the store")
	}
	object(t, newObjects, "NetworkPolicy", "oberth-store-ingress")
}

// Keep the namespace and Pod selectors ANDed, including after a custom namespace render.
func TestStoreIngressNamespacesAndPodLabelsStayCombined(t *testing.T) {
	t.Parallel()
	var policy networkingv1.NetworkPolicy
	decodeObject(t, object(t, rendered(t, nil), "NetworkPolicy", "oberth-store-ingress"), &policy)
	for _, rule := range policy.Spec.Ingress {
		for _, peer := range rule.From {
			if peer.NamespaceSelector == nil || peer.PodSelector == nil ||
				len(peer.NamespaceSelector.MatchLabels) != 1 || len(peer.NamespaceSelector.MatchExpressions) != 0 ||
				peer.IPBlock != nil {
				t.Fatal("store ingress peer has an unscoped selector", peer)
			}
		}
	}
	if !reflect.DeepEqual(policy.Spec.PodSelector.MatchLabels, map[string]string{
		"app.kubernetes.io/name": "storeNative", "app.kubernetes.io/instance": "oberth", "component": "server",
	}) || len(policy.Spec.PodSelector.MatchExpressions) != 0 {
		t.Fatal("store selector differs from the bundled subchart")
	}
	if !reflect.DeepEqual(policy.Spec.Ingress[0].From[0].PodSelector, &metav1.LabelSelector{MatchLabels: map[string]string{"app": "oberth"}}) ||
		!reflect.DeepEqual(policy.Spec.Ingress[0].From[1].PodSelector, &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": "oberth-backup"}}) {
		t.Fatal("API client selectors changed")
	}
}
