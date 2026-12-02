package installer_test

import (
	"encoding/json"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"sigs.k8s.io/yaml"
)

func TestChartCollectionKeepsWorkflowResumeWindowAndArchiveSources(t *testing.T) {
	t.Parallel()
	objects := rendered(t, nil)
	data := object(t, objects, "ConfigMap", "oberth-controller-config")["data"].(map[string]any)
	var defaults wf.Workflow
	if err := yaml.Unmarshal([]byte(data["workflowDefaults"].(string)), &defaults); err != nil {
		t.Fatal(err)
	}
	ttl := defaults.Spec.TTLStrategy
	if ttl == nil || ttl.SecondsAfterSuccess == nil || *ttl.SecondsAfterSuccess != 300 || ttl.SecondsAfterCompletion == nil || *ttl.SecondsAfterCompletion != 86400 {
		t.Fatal("Workflow retention lost the failed-run resume window", ttl)
	}
	if defaults.Spec.PodGC != nil || defaults.Spec.GetVolumeClaimGC().GetStrategy() != wf.VolumeClaimGCOnSuccess {
		t.Fatal("controller collection can bypass archive handoff or delete a failed workspace", defaults.Spec.PodGC, defaults.Spec.VolumeClaimGC)
	}
	snapshot := serverJSON(t, objects)["runtime"].(map[string]any)["workflow_defaults"].(map[string]any)["workflow_defaults"]
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var served wf.Workflow
	if err = json.Unmarshal(raw, &served); err != nil {
		t.Fatal(err)
	}
	if jsonOf(t, served.Spec) != jsonOf(t, defaults.Spec) {
		t.Fatal("server seals different collection defaults from the native controller")
	}
}
