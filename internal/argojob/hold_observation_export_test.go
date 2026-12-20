package argojob

import (
	"context"
	"fmt"

	"github.com/argoproj/argo-workflows/v4/workflow/packer"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
)

// ObserveHoldsForTest runs one observer discovery without starting other workers.
func (e *Executor) ObserveHoldsForTest(ctx context.Context, b nativebinding.RunBinding) error {
	return e.ObserveHoldPassesForTest(ctx, b, 1)
}

func (e *Executor) ObserveHoldPassesForTest(ctx context.Context, b nativebinding.RunBinding, passes int) error {
	r, err := e.config.Runs.Run(ctx, b.RunID)
	if err != nil {
		return err
	}
	t := &tracking{binding: b, plan: r.Admission.Plan, holds: map[string]bool{}}
	for range passes {
		raw, err := e.Adopt(ctx, b)
		if err != nil {
			return err
		}
		w := raw.DeepCopy()
		if err := packer.DecompressWorkflow(ctx, w); err != nil {
			return err
		}
		if _, err = e.reportHolds(ctx, t, holdReportInput{graph: holdDiscoveryGraph{workflow: w, storage: workflowNodeStorage(raw)}, pods: e.config.Cache.Pods(w.Name)}); err != nil {
			return err
		}
	}
	return nil
}

// DiscoverHoldForTest probes one candidate with the caller's observation budget.
func (e *Executor) DiscoverHoldForTest(ctx, batch context.Context, b nativebinding.RunBinding, uid string) error {
	w, err := e.unpackedHold(ctx, b)
	if err != nil {
		return err
	}
	pods := e.config.Cache.Pods(w.Name)
	for _, h := range holdCandidates(w, pods, b.RunID) {
		if h.PodUID == uid {
			p := boundPod(w, w.Status.Nodes[h.NodeID], pods)
			key, ready := holdPodIdentity(p)
			e.discoverHold(ctx, batch, holdProbe{key: key, pod: p, graph: holdDiscoveryGraph{workflow: w}, observation: holdObservation{workflow: w.Name, hold: h, ready: ready}})
			return nil
		}
	}
	return fmt.Errorf("hold candidate %q absent", uid)
}

func (e *Executor) ObservedHoldAvailabilityForTest(ctx context.Context, b nativebinding.RunBinding, h model.LiveHold) model.LiveHold {
	e.observeHoldAvailability(ctx, &tracking{binding: b}, &h)
	return h
}
