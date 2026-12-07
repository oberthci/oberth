package argojob

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
)

// Capture follows classification so native prose cannot supply a public reason.
// Evidence is bounded per run/step diagnostic, independently of event retention.
func captureFailureEvidence(out *Observation, in Projection) {
	w := out.workflow
	redactFailureDetails(out)
	for i := range out.Steps {
		step := &out.Steps[i]
		id := latestNode(step.Attempts)
		n, found := w.Status.Nodes[id]
		if !found || !failureEvidenceNeeded(n, nil) {
			continue
		}
		p := boundPod(w, n, in.Pods)
		if !failureEvidenceNeeded(n, p) {
			continue
		}
		step.Detail = redactFailureEvidence(step.Detail)
		evidence := failureEvidence{body: previousFailureEvidence(in.Previous, step.Path, id)}
		evidence.add("Workflow node", n.Message)
		if p != nil {
			evidence.pod(n, p, in)
		}
		evidence.events(in.Events, "Workflow", w.Namespace, w.UID)
		if step.Diagnostic != nil {
			step.Diagnostic.Evidence = evidence.body
		}
	}
	captureRunFailureEvidence(out, in)
}

func redactFailureDetails(out *Observation) {
	w := out.workflow
	if out.Status == stepmodel.RunFailed || quotaRefusal(w.Status.Message) {
		out.Detail = redactFailureEvidence(out.Detail)
	}
	for i := range out.Nodes {
		if out.Nodes[i].Status == stepmodel.StepFailed {
			out.Nodes[i].Message = redactFailureEvidence(out.Nodes[i].Message)
		}
	}
}
func previousFailureEvidence(previous []stepmodel.RunStep, path, id string) string {
	for _, step := range previous {
		if step.Path == path && latestNode(step.Attempts) == id && step.Diagnostic != nil {
			return step.Diagnostic.Evidence
		}
	}
	return ""
}

func captureRunFailureEvidence(out *Observation, in Projection) {
	if out.Diagnostic == nil {
		return
	}
	w := out.workflow
	evidence := failureEvidence{}
	if out.Status == stepmodel.RunFailed || quotaRefusal(w.Status.Message) {
		evidence.body = limitFailureEvidence(out.Diagnostic.Evidence)
		evidence.add("Workflow", w.Status.Message)
		evidence.events(in.Events, "Workflow", w.Namespace, w.UID)
	}
	for _, step := range out.Steps {
		if step.Diagnostic != nil && out.Failure != nil && step.Path == out.Failure.Step {
			evidence.body = joinFailureEvidence(evidence.body, step.Diagnostic.Evidence)
		}
	}
	out.Diagnostic.Evidence = evidence.body
}

func failureEvidenceNeeded(n wf.NodeStatus, p *core.Pod) bool {
	return n.Phase == wf.NodeFailed || n.Phase == wf.NodeError || nodeQuotaRefused(n, p) || nodePodRefused(n, p)
}

type failureEvidence struct{ body string }

func (e *failureEvidence) pod(n wf.NodeStatus, p *core.Pod, in Projection) {
	e.add("Pod", p.Status.Reason, p.Status.Message)
	e.containers(p.Status.InitContainerStatuses)
	e.containers(p.Status.ContainerStatuses)
	for _, c := range p.Status.Conditions {
		if c.Status == core.ConditionFalse || c.Type == core.DisruptionTarget {
			e.add("Pod condition "+redactFailureSource(string(c.Type)), string(c.Status), c.Reason, c.Message)
		}
	}
	if assignedEvictedPod(p) {
		e.node(n, p.Spec.NodeName, in.Nodes)
	}
	e.events(in.Events, "Pod", p.Namespace, p.UID)
}
func (e *failureEvidence) containers(statuses []core.ContainerStatus) {
	for _, c := range statuses {
		if state := c.State.Terminated; state != nil && (state.ExitCode != 0 || state.Reason == "OOMKilled") {
			e.add("Container "+redactFailureSource(c.Name), state.Reason, fmt.Sprintf("exit %d", state.ExitCode), state.Message)
		}
		if state := c.State.Waiting; state != nil {
			e.add("Container waiting "+redactFailureSource(c.Name), state.Reason, state.Message)
		}
	}
}
func (e *failureEvidence) node(n wf.NodeStatus, name string, nodes []*core.Node) {
	for _, node := range slices.Backward(nodes) {
		if node.Name != name {
			continue
		}
		for _, c := range node.Status.Conditions {
			if c.Type == core.NodeReady && c.Status != core.ConditionTrue || pressureAtFailure(n, c) {
				e.add("Node condition "+redactFailureSource(string(c.Type)), string(c.Status), c.Reason, c.Message)
			}
		}
	}
}

func (e *failureEvidence) add(source string, parts ...string) {
	text := strings.TrimSpace(redactFailureMessage(strings.Join(parts, " ")))
	// Message continuations cannot impersonate source headers after reload.
	text = strings.ReplaceAll(text, "\n", "\n  ")
	if text != "" && !strings.Contains("\n"+e.body, "\n"+source+":") {
		e.body = joinFailureEvidence(e.body, source+": "+text)
	}
}
func (e *failureEvidence) events(events []core.Event, kind, namespace string, uid types.UID) {
	if uid == "" {
		return
	}
	related := slices.DeleteFunc(slices.Clone(events), func(event core.Event) bool {
		ref := event.InvolvedObject
		return ref.UID != uid || ref.Kind != kind || ref.Namespace != namespace || event.Namespace != namespace
	})
	slices.SortFunc(related, func(a, b core.Event) int {
		return cmp.Or(a.LastTimestamp.Compare(b.LastTimestamp.Time), strings.Compare(string(a.UID), string(b.UID)), strings.Compare(a.Reason, b.Reason), strings.Compare(a.Message, b.Message))
	})
	for _, event := range related {
		e.add(kind+" event "+redactFailureSource(event.Reason), event.Message)
	}
}

func joinFailureEvidence(old, next string) string {
	old, next = limitFailureEvidence(old), limitFailureEvidence(next)
	if next == "" || strings.Contains("\n"+old+"\n", "\n"+next+"\n") {
		return old
	}
	if old == "" {
		return next
	}
	return limitFailureEvidence(old + "\n" + next)
}
