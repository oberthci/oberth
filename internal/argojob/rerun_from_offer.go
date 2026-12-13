package argojob

import (
	"context"
	"maps"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

// rerunOffers keeps the answer for one Workflow version and hold: a settled run
// is observed every second, and planning every upstream step is not free.
type rerunOffers struct {
	version string
	hold    model.HeldNotice
	allowed map[string]bool
}

func (o *rerunOffers) steps(ctx context.Context, w *wf.Workflow, in fromStepInput) map[string]bool {
	if o == nil {
		return nil
	}
	key := model.HeldNotice{NodeID: in.hold.NodeID, PodUID: in.hold.PodUID, Generation: in.hold.Generation}
	if w.ResourceVersion == "" || o.version != w.ResourceVersion || o.hold != key {
		allowed := rerunFromSteps(ctx, w, in)
		if ctx.Err() != nil {
			return nil
		}
		*o = rerunOffers{version: w.ResourceVersion, hold: key, allowed: allowed}
	}
	return maps.Clone(o.allowed)
}

// rerunFromSteps offers a step only when the dispatch planner accepts it. The
// native ancestors only bound how many steps are planned, and the time limit
// keeps a chain of hundreds from delaying the observer; it then offers fewer.
func rerunFromSteps(ctx context.Context, w *wf.Workflow, in fromStepInput) map[string]bool {
	ctx, cancel := context.WithTimeout(ctx, holdDiscoveryBudget)
	defer cancel()
	allowed := map[string]bool{}
	upstream := upstreamPaths(w, in.hold.NodeID)
	for _, entry := range in.plan.Entries {
		if ctx.Err() != nil {
			break
		}
		if !upstream[entry.Path] {
			continue
		}
		in.from = entry.Path
		_, _, err := planFromStep(ctx, w, in)
		if err != nil && publicerr.Classify(err).Reason() == reasonResumeFinish {
			return allowed // Another running attempt refuses every step alike.
		}
		if err == nil {
			allowed[entry.Path] = true
		}
	}
	return allowed
}

func upstreamPaths(w *wf.Workflow, id string) map[string]bool {
	parents := map[string][]string{}
	for parent, n := range w.Status.Nodes {
		for _, child := range n.Children {
			parents[child] = append(parents[child], parent)
		}
	}
	paths, seen, names := indexPaths(w), map[string]bool{id: true}, map[string]bool{}
	for queue := []string{id}; len(queue) > 0; queue = queue[1:] {
		for _, parent := range parents[queue[0]] {
			if !seen[parent] {
				seen[parent] = true
				names[paths[parent].name] = true
				queue = append(queue, parent)
			}
		}
	}
	return names
}
