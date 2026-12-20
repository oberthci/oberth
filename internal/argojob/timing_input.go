package argojob

import (
	"crypto/sha256"
	"encoding/json"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argowatch"
)

// A bounded fingerprint prevents a full resync from reintroducing attempts
// already omitted by the receipt budget. Source breaks still require recovery.
func (t *timingOwner) sameWorkflowInput(w *wf.Workflow, event argowatch.NativeObservation) bool {
	body, err := json.Marshal(struct {
		Spec   wf.WorkflowSpec
		Status wf.WorkflowStatus
	}{w.Spec, w.Status})
	if err != nil {
		return false
	}
	fingerprint := sha256.Sum256(body)
	same := t.workflowSeen && fingerprint == t.workflowFingerprint && t.workflowDeleted == event.Deleted && !needsTimingReobservation(t.workflow, event)
	if event.Sequence != 0 {
		// A cache snapshot cannot stand in for the ordered event it overtook.
		t.workflowFingerprint, t.workflowSeen, t.workflowDeleted = fingerprint, true, event.Deleted
	}
	return same
}

// Duplicate facts do not move a trustworthy endpoint or dirty a row. Their
// input watermark still rejects a later out-of-order callback in this process.
func (t *timingOwner) advanceTimingInput(event argowatch.NativeObservation) {
	for i := range t.workflow.Sources {
		source := &t.workflow.Sources[i]
		if source.Source == event.Source && source.Epoch == event.Epoch && event.Sequence > source.Sequence {
			source.Sequence = event.Sequence
		}
	}
}
