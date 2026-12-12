package argojob_test

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

// These downstream fixtures exercise timing, continuity and deadlines with a
// literal issued source locator. Authored source declarations now refuse when
// armed; TestHoldSourceLocationRefuses exercises the unmodified admission hook.
// Restore declarations afterwards so the source-binding seal stays exact.
func literalSourceFixture(t *testing.T, hooks admissioncontract.PrepareHooks) admissioncontract.PrepareHooks {
	t.Helper()
	native := hooks.TransformNative
	hooks.TransformNative = func(ctx context.Context, w *wf.Workflow, in admissioncontract.TransformInput) error {
		if source := w.Spec.Arguments.GetParameterByName("oberth-source"); source != nil && source.Value != nil {
			raw, err := json.Marshal(w)
			compositionOK(t, err)
			literal, err := json.Marshal(source.Value.String())
			compositionOK(t, err)
			authored := []byte(`"key":"` + argoworkflow.SourceArtifactKey + `"`)
			issued := append([]byte(`"key":`), literal...)
			raw = bytes.ReplaceAll(raw, authored, issued)
			compositionOK(t, json.Unmarshal(raw, w))
			defer func() {
				raw, err := json.Marshal(w)
				compositionOK(t, err)
				compositionOK(t, json.Unmarshal(bytes.ReplaceAll(raw, issued, authored), w))
			}()
		}
		return native(ctx, w, in)
	}
	return hooks
}
