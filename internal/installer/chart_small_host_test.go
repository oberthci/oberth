package installer_test

import (
	"encoding/json"
	"fmt"
	"strconv"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	resources "k8s.io/component-helpers/resource"
)

func TestServerCPUDefaultFitsSmallHostWithRuns(t *testing.T) {
	objects := rendered(t, nil)
	var controls int64
	for _, shape := range [][2]string{{"Deployment", "oberth"}, {"Deployment", installer.ControllerDeployment}, {"StatefulSet", "oberth-store"}} {
		template := object(t, objects, shape[0], shape[1])["spec"].(map[string]any)["template"]
		var pod corev1.Pod
		if err := json.Unmarshal([]byte(jsonOf(t, template)), &pod); err != nil {
			t.Fatal(err)
		}
		requests := resources.PodRequests(&pod, resources.PodResourcesOptions{})
		controls += requests.Cpu().MilliValue()
	}
	for _, cpu := range []int64{2000, 4000} {
		t.Run(fmt.Sprintf("%dm", cpu), func(t *testing.T) {
			f := setup(t)
			node := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "small"}, Status: corev1.NodeStatus{
				Allocatable: corev1.ResourceList{corev1.ResourceCPU: *resource.NewMilliQuantity(cpu, resource.DecimalSI), corev1.ResourceMemory: resource.MustParse("8Gi")},
				Conditions:  []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			}}
			if err := f.client.Tracker().Add(node); err != nil {
				t.Fatal(err)
			}
			var err error
			f.choices.Values, err = installer.RunSizingChoices(fmt.Sprintf(`{"allocatableMilliCPU":%d,"nonRunMilliCPU":500,"typicalPodMilliCPU":[500]}`, cpu))
			if err != nil {
				t.Fatal(err)
			}
			p, err := f.engine.Prepare(t.Context(), f.release, f.choices)
			if err != nil {
				t.Fatalf("small-host capacity check: %v", err)
			}
			defer p.Close()
			if controls+500+500 > cpu {
				t.Fatalf("controls, services and one run need %dm, host has %dm", controls+1000, cpu)
			}
			data := object(t, rendered(t, f.charts.Previews[0].Values), "ConfigMap", "oberth-controller-config")["data"].(map[string]any)
			cap, err := strconv.ParseInt(fmt.Sprint(data["parallelism"]), 10, 64)
			if err != nil || cap < 1 || controls+500+cap*500 > cpu {
				t.Fatalf("invalid small-host capacity %v for %dm controls on %dm host", data["parallelism"], controls, cpu)
			}
			t.Logf("capacity check accepted: controls=%dm, services=500m, host=%dm, 500m run cap=%d", controls, cpu, cap)
		})
	}
}
