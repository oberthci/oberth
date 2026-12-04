package argojob

import (
	"context"
	"errors"
	"slices"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
)

const holdDiscoveryInterval = 15 * time.Second
const holdDiscoveryTimeout = 2 * time.Second

// Restarts invalidate both positive and negative receipts, even with the same UID.
type holdPodKey struct {
	uid     string
	restart int32
}

type holdObservation struct {
	workflow string
	hold     model.LiveHold
	next     time.Time
	ready    bool
	active   bool
}

func holdPodIdentity(p *core.Pod) (holdPodKey, bool) {
	key := holdPodKey{uid: string(p.UID)}
	for _, c := range p.Status.ContainerStatuses {
		if c.Name == "main" {
			key.restart = c.RestartCount
			return key, c.Ready
		}
	}
	return key, false
}

func (e *Executor) observedHold(p *core.Pod, candidate model.LiveHold) model.LiveHold {
	key, _ := holdPodIdentity(p)
	e.holdMu.Lock()
	defer e.holdMu.Unlock()
	if memo, ok := e.holdObservations[key]; ok && sameHoldCandidate(memo.hold, candidate) {
		h := memo.hold
		h.Results = slices.Clone(h.Results)
		return h
	}
	candidate.AvailabilityUnknown = true
	holdAvailability(&candidate, unavailable(nil))
	return candidate
}

func sameHoldCandidate(a, b model.LiveHold) bool {
	return a.RunID == b.RunID && a.NodeID == b.NodeID && a.PodName == b.PodName && a.PodUID == b.PodUID && a.Step == b.Step
}

func (e *Executor) observedHolds(ctx context.Context, b nativebinding.RunBinding) ([]model.LiveHold, error) {
	w, err := e.unpackedHold(ctx, b)
	if err != nil {
		return nil, err
	}
	pods := e.config.Cache.Pods(w.Name)
	out := []model.LiveHold{}
	for _, h := range holdCandidates(w, pods, b.RunID) {
		p := boundPod(w, w.Status.Nodes[h.NodeID], pods)
		h = e.observedHold(p, h)
		if h.AvailabilityUnknown || h.State == "held" {
			out = append(out, h)
		}
	}
	return out, ctx.Err()
}

// Discover every candidate before checking eligibility, so sibling checks share
// this observation rather than multiplying status execs for parallel holds.
func (e *Executor) discoverHolds(ctx context.Context, t *tracking, w *wf.Workflow, pods []*core.Pod) []model.LiveHold {
	holds := holdCandidates(w, pods, t.binding.RunID)
	active := map[holdPodKey]bool{}
	for i, h := range holds {
		p := boundPod(w, w.Status.Nodes[h.NodeID], pods)
		key, ready := holdPodIdentity(p)
		active[key] = true
		holds[i] = e.discoverHold(ctx, holdObservation{workflow: w.Name, hold: h, ready: ready}, key)
	}
	e.holdMu.Lock()
	for key, memo := range e.holdObservations {
		if memo.workflow == w.Name && !active[key] {
			delete(e.holdObservations, key)
		}
	}
	e.holdMu.Unlock()
	return holds
}

func (e *Executor) discoverHold(ctx context.Context, candidate holdObservation, key holdPodKey) model.LiveHold {
	e.holdMu.Lock()
	memo, seen := e.holdObservations[key]
	e.holdMu.Unlock()
	now := e.config.Now()
	seen = seen && sameHoldCandidate(memo.hold, candidate.hold)
	if seen && !memo.active && !candidate.ready && now.Before(memo.next) {
		e.queue.AddAfter(candidate.workflow, memo.next.Sub(now))
		return memo.hold
	}
	probe, cancel := context.WithTimeout(ctx, min(holdDiscoveryTimeout, e.config.ObservationTimeout))
	err := e.queryHold(probe, &candidate.hold)
	cancel()
	if err != nil {
		e.logError(ctx, candidate.hold.RunID, errors.Join(err, errors.Unwrap(err)))
	}
	if candidate.hold.AvailabilityUnknown {
		holdAvailability(&candidate.hold, unavailable(err))
	}
	interval := candidate.discoveryInterval(seen && memo.active)
	candidate.next = e.config.Now().Add(interval)
	e.holdMu.Lock()
	e.holdObservations[key] = candidate
	e.holdMu.Unlock()
	e.queue.AddAfter(candidate.workflow, interval)
	return candidate.hold
}

func (o *holdObservation) discoveryInterval(wasActive bool) time.Duration {
	// A failed probe must not forget a confirmed hold or in-flight rerun.
	o.active = o.hold.State == "held" || o.hold.State == "rerunning" || o.hold.AvailabilityUnknown && wasActive
	if o.ready || o.active {
		return time.Second
	}
	return holdDiscoveryInterval
}

// Keep live eligibility, helper clocks and timing independent of receipt writes.
func (e *Executor) observeLiveHold(ctx context.Context, t *tracking, h model.LiveHold) model.LiveHold {
	if h.State == "held" {
		e.observeHoldAvailability(ctx, t, &h)
	}
	e.saveObservedHold(h)
	e.timingHold(ctx, t, h)
	return h
}

func (e *Executor) saveObservedHold(h model.LiveHold) {
	e.holdMu.Lock()
	defer e.holdMu.Unlock()
	for key, memo := range e.holdObservations {
		if sameHoldCandidate(memo.hold, h) {
			memo.hold = h
			e.holdObservations[key] = memo
		}
	}
}

func (e *Executor) forgetObservedHolds(workflow string) {
	e.holdMu.Lock()
	defer e.holdMu.Unlock()
	for key, memo := range e.holdObservations {
		if memo.workflow == workflow {
			delete(e.holdObservations, key)
		}
	}
}
