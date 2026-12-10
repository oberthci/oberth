package installer_test

import (
	"encoding/json"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestControlPodResourceDefaults(t *testing.T) {
	t.Parallel()
	objects := rendered(t, nil)
	for _, tc := range []struct {
		kind, name, cpu, memory, limit string
	}{
		{"Deployment", "oberth", "3", "1Gi", ""},
		{"Deployment", "oberth-controller-workflow-controller", "100m", "512Mi", ""},
		{"StatefulSet", "oberth-store", "50m", "128Mi", "512Mi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			template := object(t, objects, tc.kind, tc.name)["spec"].(map[string]any)["template"]
			var pod corev1.PodTemplateSpec
			if err := json.Unmarshal([]byte(jsonOf(t, template)), &pod); err != nil {
				t.Fatal(err)
			}
			if len(pod.Spec.Containers) != 1 {
				t.Fatal("unexpected control Pod containers", pod.Spec.Containers)
			}
			r := pod.Spec.Containers[0].Resources
			if r.Requests.Cpu().Cmp(resource.MustParse(tc.cpu)) != 0 || r.Requests.Memory().Cmp(resource.MustParse(tc.memory)) != 0 {
				t.Fatal("control Pod requests differ", r)
			}
			if !r.Limits.Cpu().IsZero() {
				t.Fatal("control Pod CPU bursts are capped", r)
			}
			assertControlMemoryLimit(t, r, tc.limit)
		})
	}
}

func assertControlMemoryLimit(t *testing.T, r corev1.ResourceRequirements, limit string) {
	t.Helper()
	if limit == "" {
		if !r.Limits.Memory().IsZero() {
			t.Fatal("control Pod memory is capped", r)
		}
	} else if r.Limits.Memory().Cmp(resource.MustParse(limit)) != 0 {
		t.Fatal("control Pod memory limit differs", r)
	}
}

func TestServerCPURequestLeavesRunConfigurationUnchanged(t *testing.T) {
	t.Parallel()
	before := rendered(t, map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": "500m"}}})
	after := rendered(t, nil)
	if len(before) != len(after) {
		t.Fatal("server CPU request changed the resource inventory")
	}
	for _, old := range before {
		metadata := old["metadata"].(map[string]any)
		kind, name := old["kind"].(string), metadata["name"].(string)
		next := object(t, after, kind, name)
		if kind == "Deployment" && name == "oberth" {
			spec := next["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
			container := spec["containers"].([]any)[0].(map[string]any)
			container["resources"].(map[string]any)["requests"].(map[string]any)["cpu"] = "500m"
		}
		if jsonOf(t, old) != jsonOf(t, next) {
			t.Fatal("server CPU request changed another resource", kind, name)
		}
	}
}

func TestServerCPUWeightExceedsReportedRuns(t *testing.T) {
	t.Parallel()
	server := serverDeployment(t, rendered(t, nil)).Spec.Template.Spec.Containers[0]
	milliCPU := server.Resources.Requests.Cpu().MilliValue()
	// Kubelet MilliCPUToShares and runc v1.2.6's linear shares-to-weight mapping,
	// matching the reported 250m server weight of 10.
	shares := min(max(milliCPU*1024/1000, 2), 262144)
	weight := 1 + (shares-2)*9999/262142
	if weight <= 100 {
		t.Fatalf("server %dm: cpu.shares=%d cpu.weight=%d, must exceed reported CI weights 51-100", milliCPU, shares, weight)
	}
	t.Logf("server %dm: cpu.shares=%d cpu.weight=%d; reported CI weights=51-100", milliCPU, shares, weight)
}
