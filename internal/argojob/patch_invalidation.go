package argojob

import (
	"context"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/workflow/packer"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Current plans have whole-tree checkouts and no side-effect-free replay contract.
// Qualify affected passes instead of replaying arbitrary authored commands.
func passedSourceSteps(ctx context.Context, plan admissioncontract.Plan, w *wf.Workflow, changed bool) ([]string, error) {
	if !changed {
		return nil, nil
	}
	o, err := Project(ctx, Projection{Plan: plan, Workflow: w})
	if err != nil {
		return nil, err
	}
	scopes := make(map[string]string, len(plan.Entries))
	for _, entry := range plan.Entries {
		scopes[entry.Path] = entry.SourceScope
	}
	var paths []string
	for _, step := range o.Steps {
		// Unresolved/dynamic and older plans have no proof of disjoint inputs.
		if step.Status == stepmodel.StepPassed && scopes[step.Path] != "none" {
			paths = append(paths, step.Path)
		}
	}
	return paths, nil
}

type patchFlight struct {
	run        stateport.Run
	workflow   *wf.Workflow
	captured   time.Time
	changed    bool
	heldStep   string
	deliveries []runlog.InfrastructureReceipt
}

// Overlay selection shares the patch gate with capture. A missing delivery is
// unknown: every observed native attempt is conservatively pre-patch in flight.
func inFlightSourceSteps(ctx context.Context, in patchFlight) ([]string, error) {
	if !in.changed {
		return nil, nil
	}
	statuses := patchSourceActivity(in.workflow)
	var paths []string
	for _, entry := range in.run.Admission.Plan.Entries {
		// This hold reruns its captured tree. Other captures' invalidations
		// remain durable: its tree can still lack another hold's edits.
		if entry.SourceScope == "none" || entry.Path == in.heldStep {
			continue
		}
		active, exists := statuses[entry.Path]
		if exists && !active {
			continue
		}
		before, after := sourceAtCapture(in.deliveries, in, entry.Path)
		if before || exists && !after {
			paths = append(paths, entry.Path)
		}
	}
	return paths, ctx.Err()
}

func patchSourceActivity(w *wf.Workflow) map[string]bool {
	statuses := map[string]bool{}
	native := indexPaths(w)
	for _, n := range w.Status.Nodes {
		if n.Type == wf.NodeTypePod {
			path := native[n.ID].name
			statuses[path] = statuses[path] || !n.Phase.Fulfilled(nil)
		}
	}
	return statuses
}

func sourceAtCapture(deliveries []runlog.InfrastructureReceipt, in patchFlight, path string) (before, after bool) {
	registered := false
	for _, d := range deliveries {
		if d.WorkflowUID != string(in.workflow.UID) || d.Step != path {
			continue
		}
		early := deliveryBeforePatch(d, in.captured)
		switch d.Kind {
		case "pod":
			registered = registered || early
		case "source":
			before = before || early
			after = after || !early
		}
	}
	// An actual source receipt takes precedence over earlier Pod registration.
	return before || !after && registered, after
}

func (e *Executor) patchDeliveries(ctx context.Context, id string) []runlog.InfrastructureReceipt {
	if e.config.Infrastructure == nil {
		return nil
	}
	deliveries, err := e.config.Infrastructure.Deliveries(ctx, id)
	if err != nil {
		return nil
	}
	return deliveries
}

func patchSourceInvalidation(ctx context.Context, in patchFlight) ([]string, []string, error) {
	passed, err := passedSourceSteps(ctx, in.run.Admission.Plan, in.workflow, in.changed)
	if err != nil {
		return nil, nil, err
	}
	inFlight, err := inFlightSourceSteps(ctx, in)
	return passed, inFlight, err
}

// Read through the API under the overlay gate. An informer snapshot can predate
// a sibling's init delivery, which itself required a persisted native node.
func (e *Executor) patchCaptureWorkflow(ctx context.Context, b nativebinding.RunBinding, w *wf.Workflow) (*wf.Workflow, error) {
	if e.config.Workflows == nil {
		return w, nil
	}
	current, err := e.config.Workflows.Get(ctx, b.Workflow.Name, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	if err = e.verifyObserved(ctx, b, current); err != nil {
		return nil, err
	}
	current = current.DeepCopy()
	if err = packer.DecompressWorkflow(ctx, current); err != nil {
		return nil, err
	}
	return current, e.hydrateHoldNodes(ctx, current)
}

func deliveryBeforePatch(d runlog.InfrastructureReceipt, captured time.Time) bool {
	return d.StartedAt.IsZero() || !d.StartedAt.After(captured) || d.Uncertain
}
