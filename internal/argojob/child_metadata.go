package argojob

import (
	"context"
	"encoding/json"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
)

// completeChildRunLabel follows live verification against durable child custody
// and its sealed spec. Argo skips labelsFrom after postponing a child as Pending.
// The UID and version tests keep that verification attached to this exact object.
func (e *Executor) completeChildRunLabel(ctx context.Context, w *wf.Workflow) (*wf.Workflow, error) {
	if w.Labels[nativebinding.RunLabel] != "" {
		return w, nil
	}
	body, err := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": string(w.UID)},
		{"op": "test", "path": "/metadata/resourceVersion", "value": w.ResourceVersion},
		{"op": "add", "path": "/metadata/labels/oberth.ci~1run", "value": w.Name},
	})
	if err != nil {
		return nil, err
	}
	w, err = e.config.Workflows.Patch(ctx, PatchRequest{Name: w.Name, Body: body})
	if err != nil {
		return nil, unavailable(err)
	}
	return w, nil
}
