package argojob

import (
	"context"
	"slices"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/types"
)

// Events is the namespace-scoped event read needed only at failure capture.
type Events interface {
	List(context.Context, meta.ListOptions) (*core.EventList, error)
}

// NodeConditions reads the assigned node's condition message at failure time.
type NodeConditions interface {
	Get(context.Context, string, meta.GetOptions) (*core.Node, error)
}

type failureEventCapture struct {
	executor    *Executor
	projection  Projection
	seen        map[types.UID]bool
	nodes       map[string]bool
	unavailable bool
}

func (e *Executor) failureEvents(ctx context.Context, in Projection, out *Observation) error {
	if !hasFailureEvidence(*out) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := e.retainWorkflowFailure(ctx, in, out); err != nil {
		return err
	}
	capture := failureEventCapture{executor: e, projection: in, seen: map[types.UID]bool{}, nodes: map[string]bool{}}
	w := out.workflow
	needed := w.Status.Phase == wf.WorkflowFailed || w.Status.Phase == wf.WorkflowError || quotaRefusal(w.Status.Message)
	for _, n := range w.Status.Nodes {
		if !failureEvidenceNeeded(n, nil) {
			continue
		}
		p := boundPod(w, n, in.Pods)
		if !failureEvidenceNeeded(n, p) {
			continue
		}
		needed = true
		if p != nil {
			capture.events(ctx, p.UID)
			capture.node(ctx, p)
		}
	}
	if needed {
		capture.events(ctx, w.UID)
	}
	captureFailureEvidence(out, capture.projection)
	if capture.unavailable {
		e.config.Logger.WarnContext(ctx, "Failure event capture unavailable", "workflow", w.Name)
	}
	return nil
}

func (c *failureEventCapture) events(ctx context.Context, uid types.UID) {
	if c.executor.config.Events == nil || uid == "" || c.seen[uid] {
		return
	}
	c.seen[uid] = true
	list, err := c.executor.config.Events.List(ctx, meta.ListOptions{FieldSelector: fields.OneTermEqualSelector("involvedObject.uid", string(uid)).String(), Limit: 64})
	if err != nil {
		c.unavailable = true
		return
	}
	if list != nil {
		c.projection.Events = append(c.projection.Events, list.Items[:min(64, len(list.Items))]...)
	}
}

func (c *failureEventCapture) node(ctx context.Context, p *core.Pod) {
	if !assignedEvictedPod(p) || c.nodes[p.Spec.NodeName] || c.executor.config.NodeConditions == nil {
		return
	}
	c.nodes[p.Spec.NodeName] = true
	node, err := c.executor.config.NodeConditions.Get(ctx, p.Spec.NodeName, meta.GetOptions{})
	if err == nil && node != nil && node.Name == p.Spec.NodeName {
		// Only the evidence copy receives raw condition text; classification used the cache.
		c.projection.Nodes = append(c.projection.Nodes, node)
	}
}

func hasFailureEvidence(out Observation) bool {
	return out.Status == stepmodel.RunFailed || out.Diagnostic != nil && out.Diagnostic.Evidence != "" || hasStepFailureEvidence(out.Steps)
}

// A node-less refusal has no step snapshot to carry its events through recovery.
func (e *Executor) retainWorkflowFailure(ctx context.Context, in Projection, out *Observation) error {
	if hasStepFailureEvidence(out.Steps) || e.config.Runs == nil {
		return nil
	}
	run, err := e.config.Runs.Run(ctx, in.RunID)
	if err != nil {
		return err
	}
	if run.Diagnostic != nil && run.Diagnostic.WorkflowUID == string(out.workflow.UID) && (run.Diagnostic.Evidence != "" || len(run.Diagnostic.FailureFacts) != 0) {
		out.Diagnostic.Evidence = run.Diagnostic.Evidence
		out.Diagnostic.FailureFacts = slices.Clone(run.Diagnostic.FailureFacts)
	}
	return nil
}

func hasStepFailureEvidence(steps []stepmodel.RunStep) bool {
	return slices.ContainsFunc(steps, func(s stepmodel.RunStep) bool { return s.Diagnostic != nil && s.Diagnostic.Evidence != "" })
}
