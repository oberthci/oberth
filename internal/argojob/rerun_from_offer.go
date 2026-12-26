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
	next    int
}

func (o *rerunOffers) steps(ctx context.Context, w *wf.Workflow, in fromStepInput) map[string]bool {
	if o == nil {
		return nil
	}
	key := model.HeldNotice{NodeID: in.hold.NodeID, PodUID: in.hold.PodUID, Generation: in.hold.Generation}
	if w.ResourceVersion == "" || o.version != w.ResourceVersion || o.hold != key {
		*o = rerunOffers{version: w.ResourceVersion, hold: key, allowed: map[string]bool{}}
	}
	if o.next < len(in.plan.Entries) {
		o.advance(ctx, w, in)
	}
	if ctx.Err() != nil {
		return nil
	}
	return maps.Clone(o.allowed)
}

// Only the dispatch planner decides eligibility. Keep the next unexamined
// entry across observation budgets, never across a Workflow or hold change.
func (o *rerunOffers) advance(ctx context.Context, w *wf.Workflow, in fromStepInput) {
	ctx, cancel := context.WithTimeout(ctx, holdDiscoveryBudget)
	defer cancel()
	upstream := upstreamPaths(w, in.hold.NodeID)
	entries := in.plan.Entries
	for ; o.next < len(entries) && ctx.Err() == nil; o.next++ {
		path := entries[o.next].Path
		if !upstream[path] {
			continue
		}
		in.from = in.plan.StepSelector(path)
		_, _, err := planFromStep(ctx, w, in)
		if err == nil {
			o.allowed[path] = true
		} else if ctx.Err() != nil {
			return
		} else if publicerr.Classify(err).Reason() == reasonResumeFinish {
			o.next = len(entries) // A running sibling blocks every step in this version.
			return
		}
	}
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
