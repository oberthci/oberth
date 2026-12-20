package argojob

import (
	"fmt"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Native success retains authored failure handling; cancellation cannot hide a
// failed logical step unless its invocation explicitly tolerates that failure.
func runVerdict(w *wf.Workflow, steps []stepmodel.RunStep, cancellationAccepted bool) (stepmodel.RunStatus, string) {
	// A run its hold pause ended was stopped by Oberth, not by a user: it
	// failed, for the reason its hold ended (#2618).
	if reason := heldRunEnd(w); reason != "" {
		return stepmodel.RunFailed, reason
	}
	cancelled := cancellationAccepted || w.Spec.Shutdown.Enabled()
	if w.Status.Phase == wf.WorkflowSucceeded {
		if nonToleratedFailure(w, steps) {
			if cancelled {
				return stepmodel.RunCancelled, reasonStopped
			}
			if !slices.ContainsFunc(steps, func(s stepmodel.RunStep) bool { return s.Status == stepmodel.StepPassed }) {
				return stepmodel.RunFailed, reasonRunFailed
			}
		}
		if root, ok := w.Status.Nodes[w.Name]; w.Spec.Shutdown.Enabled() && (!ok || root.Phase != wf.NodeSucceeded) {
			return stepmodel.RunCancelled, reasonStopped
		}
		return stepmodel.RunPassed, reasonPassed
	}
	if cancelled {
		return stepmodel.RunCancelled, reasonStopped
	}
	return stepmodel.RunFailed, reasonRunFailed
}

func nonToleratedFailure(w *wf.Workflow, steps []stepmodel.RunStep) bool {
	var retries map[string]retryPrefix
	for _, step := range steps {
		if step.Status != stepmodel.StepFailed && step.FailureClass != stepmodel.FailureCancelled {
			continue
		}
		if retries == nil {
			retries = indexRetryPrefixes(w)
		}
		if !toleratedFailure(w, w.Status.Nodes[latestNode(step.Attempts)], retries) {
			return true
		}
	}
	return false
}

func toleratedFailure(w *wf.Workflow, n wf.NodeStatus, retries map[string]retryPrefix) bool {
	for range min(len(w.Status.Nodes), 2*admissioncontract.MaxNestingDepth) {
		if retry, ok := retries[n.Name]; ok {
			n = w.Status.Nodes[retry.nodeID]
			continue
		}
		parent, ok := w.Status.Nodes[n.BoundaryID]
		if !ok {
			return false
		}
		t := nodeTemplate(w, parent, admissioncontract.MaxNestingDepth)
		if t == nil {
			return false
		}
		if invocationContinues(t, strings.TrimPrefix(n.Name, parent.Name), n.Phase) {
			return true
		}
		n = parent
	}
	return false
}

func invocationContinues(t *wf.Template, suffix string, phase wf.NodePhase) bool {
	for group, steps := range t.Steps {
		for _, step := range steps.Steps {
			if inlineNodeCall(suffix, fmt.Sprintf("[%d].%s", group, step.Name)) && step.ContinuesOn(phase) {
				return true
			}
		}
	}
	if t.DAG != nil {
		for _, task := range t.DAG.Tasks {
			if inlineNodeCall(suffix, "."+task.Name) && task.ContinuesOn(phase) {
				return true
			}
		}
	}
	return false
}
