package argojob

import (
	"context"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stepmodel"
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
