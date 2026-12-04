package argojob

import (
	"encoding/json"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

// Patch after Argo creates its artifact mounts. Adding authored mounts would
// instead make Argo download into user volumes, bypassing native isolation.
func readOnlyHoldInputs(t *wf.Template) error {
	var mounts []map[string]any
	for _, a := range t.Inputs.Artifacts {
		if a.Path != "/work/src" {
			mounts = append(mounts, map[string]any{"mountPath": a.Path, "readOnly": true})
		}
	}
	if len(mounts) == 0 {
		return nil
	}
	patch := map[string]any{}
	if t.PodSpecPatch != "" {
		if err := json.Unmarshal([]byte(t.PodSpecPatch), &patch); err != nil {
			return err
		}
	}
	patch["containers"] = []any{map[string]any{"name": "main", "volumeMounts": mounts}}
	raw, err := json.Marshal(patch)
	if err == nil {
		t.PodSpecPatch = string(raw)
	}
	return err
}
