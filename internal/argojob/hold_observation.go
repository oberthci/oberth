package argojob

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
	"k8s.io/utils/clock"
)

const holdDiscoveryInterval = 15 * time.Second
const holdDiscoveryTimeout = 2 * time.Second
const holdDiscoveryBudget = 2 * time.Second
const holdDiscoveryWorkers = 4

// Restarts invalidate both positive and negative receipts, even with the same UID.
type holdPodKey struct {
	uid     string
	restart int32
}

type holdObservation struct {
	workflow      string
	hold          model.LiveHold
	published     model.LiveHold // Reader snapshot; held receipts require eligibility first.
	probeError    error          // Distinguishes transport failure from an unreadable successful reply.
	next          time.Time
	ready         bool
	active        bool
	backoff       time.Duration
	failedSince   time.Time // First completed failure; bounds tentative end logging.
	logGeneration int64     // Last confirmed helper generation for this UID/restart only.
	logRerunning  bool      // Last confirmed helper state, retained across failed probes.
	probed        time.Time // Last completed probe; shared cutoffs do not move backoff.
	attempted     time.Time // Includes interrupted attempts, for fair worker ordering.
}

type holdProbe struct {
	index       int
	key         holdPodKey
	pod         *core.Pod
	observation holdObservation
	graph       holdDiscoveryGraph
	next        time.Time
	attempted   time.Time
	priority    int
}

type holdDiscoveryGraph struct {
	workflow *wf.Workflow
	storage  holdNodeStorage // Representation before discovery expanded the nodes.
}

type holdNodeStorage struct {
	compressed string
	offloaded  string
}

func workflowNodeStorage(w *wf.Workflow) holdNodeStorage {
	return holdNodeStorage{compressed: w.Status.CompressedNodes, offloaded: w.Status.OffloadNodeStatusVersion}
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
	h, _ := e.cachedHold(p, candidate, true)
	return h
}

func (e *Executor) cachedHold(p *core.Pod, candidate model.LiveHold, published bool) (model.LiveHold, error) {
	key, _ := holdPodIdentity(p)
	e.holdMu.Lock()
	defer e.holdMu.Unlock()
	if memo, ok := e.holdObservations[key]; ok && sameHoldCandidate(memo.hold, candidate) {
		h := memo.hold
		if published {
			h = memo.published
		}
		if sameHoldCandidate(h, candidate) {
			h.Results = slices.Clone(h.Results)
			h.RerunFrom = maps.Clone(h.RerunFrom)
			return h, memo.probeError
		}
	}
	candidate.AvailabilityUnknown = true
	holdAvailability(&candidate, unavailable(nil))
	return candidate, unavailable(nil)
}

func sameHoldCandidate(a, b model.LiveHold) bool {
	return a.RunID == b.RunID && a.NodeID == b.NodeID && a.PodName == b.PodName && a.PodUID == b.PodUID && a.Step == b.Step
}

func (e *Executor) unprobedStartup(p *core.Pod, candidate model.LiveHold) bool {
	key, ready := holdPodIdentity(p)
	e.holdMu.Lock()
	memo := e.holdObservations[key]
	e.holdMu.Unlock()
	// A discovery cutoff cannot prove absence, even before a probe gets a slot.
	if ready || e.started.IsZero() || sameHoldCandidate(memo.hold, candidate) {
		return false
	}
	for _, c := range p.Status.ContainerStatuses {
		if c.Name == "main" && c.State.Running != nil {
			return c.State.Running.StartedAt.After(e.started)
		}
	}
	return false
}

func (e *Executor) observedHolds(ctx context.Context, b nativebinding.RunBinding) ([]model.LiveHold, error) {
	w, err := e.unpackedHold(ctx, b)
	if err != nil {
		return nil, err
	}
	pods := e.config.Cache.Pods(w.Name)
	out := []model.LiveHold{}
	for _, h := range liveHoldCandidates(w, holdCandidates(w, pods, b.RunID)) {
		p := boundPod(w, w.Status.Nodes[h.NodeID], pods)
		if e.unprobedStartup(p, h) {
			continue
		}
		h = e.observedHold(p, h)
		if h.AvailabilityUnknown || h.State == "held" {
			out = append(out, h)
		}
	}
	return out, ctx.Err()
}

// Terminal nodes can still have a running Pod snapshot. Their status probes
// supply diagnostics, but only unfinished nodes can supply live holds.
func liveHoldCandidates(w *wf.Workflow, holds []model.LiveHold) []model.LiveHold {
	return slices.DeleteFunc(holds, func(h model.LiveHold) bool {
		return w.Status.Nodes[h.NodeID].Phase.Completed()
	})
}

// Discover every candidate before checking eligibility, so sibling checks share
// this observation rather than multiplying status execs for parallel holds.
func (e *Executor) discoverHolds(ctx context.Context, t *tracking, graph holdDiscoveryGraph, pods []*core.Pod) ([]model.LiveHold, error) {
	w := graph.workflow
	holds := holdCandidates(w, pods, t.binding.RunID)
	if err := bindUpstreamHolds(w, holds); err != nil {
		return nil, err
	}
	active := map[holdPodKey]bool{}
	probes := make([]holdProbe, 0, len(holds))
	e.holdMu.Lock()
	for i, h := range holds {
		p := boundPod(w, w.Status.Nodes[h.NodeID], pods)
		key, ready := holdPodIdentity(p)
		active[key] = true
		probes = append(probes, holdProbe{index: i, key: key, pod: p, graph: graph, observation: holdObservation{workflow: w.Name, hold: h, ready: ready}})
	}
	for key, memo := range e.holdObservations {
		if memo.workflow == w.Name && !active[key] {
			delete(e.holdObservations, key)
		}
	}
	e.holdMu.Unlock()
	e.probeHolds(ctx, holds, probes)
	return liveHoldCandidates(w, holds), nil
}

func (e *Executor) probeHolds(ctx context.Context, holds []model.LiveHold, probes []holdProbe) {
	// The batch deadline stops new probes; running execs keep their own limit.
	// Joining the workers bounds discovery by the budget plus one exec limit.
	batch, cancel := context.WithTimeout(ctx, min(holdDiscoveryBudget, e.config.ObservationTimeout))
	defer cancel()
	e.scheduleHoldProbes(probes)
	slices.SortStableFunc(probes, func(a, b holdProbe) int {
		return cmp.Or(cmp.Compare(a.priority, b.priority), a.next.Compare(b.next), a.attempted.Compare(b.attempted))
	})
	jobs := make(chan holdProbe, len(probes))
	for _, probe := range probes {
		jobs <- probe
	}
	close(jobs)
	var workers sync.WaitGroup
	for range min(holdDiscoveryWorkers, len(probes)) {
		workers.Go(func() {
			for probe := range jobs {
				holds[probe.index] = e.discoverHold(ctx, batch, probe)
			}
		})
	}
	workers.Wait()
}

func (e *Executor) discoverHold(ctx, batch context.Context, attempt holdProbe) model.LiveHold {
	candidate, key := &attempt.observation, attempt.key
	e.holdMu.Lock()
	memo, seen := e.holdObservations[key]
	e.holdMu.Unlock()
	now := e.config.Now()
	seen = seen && sameHoldCandidate(memo.hold, candidate.hold)
	if !seen {
		memo = holdObservation{}
	}
	if seen && now.Before(candidate.discoveryNext(memo)) {
		e.queue.AddAfter(candidate.workflow, candidate.discoveryNext(memo).Sub(now))
		return memo.hold
	}
	// The deadline may have passed while its cancellation timer waits to run.
	deadline, limited := batch.Deadline()
	if batch.Err() != nil || limited && !(clock.RealClock{}).Now().Before(deadline) {
		return e.deferHoldProbe(attempt, memo, false)
	}
	candidate.attempted = now
	err, cutoff := e.queryHoldProbe(ctx, &attempt, memo)
	if cutoff {
		// A shared cutoff is scheduling pressure, not evidence of a pod failure.
		return e.deferHoldProbe(attempt, memo, true)
	}
	candidate.probeError = err
	if candidate.hold.AvailabilityUnknown {
		holdAvailability(&candidate.hold, unavailable(err))
	}
	interval := candidate.discoveryInterval(seen && memo.active)
	if err != nil {
		candidate.backoff = min(holdDiscoveryInterval, max(time.Second, 2*memo.backoff))
		interval = max(interval, candidate.backoff)
	}
	candidate.probed = e.config.Now()
	candidate.failedSince = holdProbeFailureSince(memo, err, candidate.probed)
	candidate.next = candidate.probed.Add(interval)
	e.saveHoldProbe(key, *candidate, memo)
	e.queue.AddAfter(candidate.workflow, interval)
	return candidate.hold
}

func (e *Executor) saveHoldProbe(key holdPodKey, candidate, memo holdObservation) {
	candidate.logGeneration = memo.logGeneration
	candidate.logRerunning = memo.logRerunning
	if candidate.hold.Generation > 0 && !candidate.hold.AvailabilityUnknown {
		candidate.logGeneration = candidate.hold.Generation
		candidate.logRerunning = candidate.hold.State == "rerunning"
	}
	// Sibling eligibility uses the raw receipt. Readers keep the last complete
	// snapshot until the observer checks eligibility and applies any hold pause.
	candidate.published = memo.published
	if candidate.hold.State != "held" || candidate.hold.AvailabilityUnknown {
		candidate.published = candidate.hold
	}
	e.holdMu.Lock()
	e.holdObservations[key] = candidate
	e.holdMu.Unlock()
}

// Current Ready/held/rerunning state takes precedence over stale due times.
// Within each class, untouched and then oldest-due pods get the worker slots.
func (e *Executor) scheduleHoldProbes(probes []holdProbe) {
	e.holdMu.Lock()
	defer e.holdMu.Unlock()
	for i := range probes {
		p := &probes[i]
		memo := e.holdObservations[p.key]
		if !sameHoldCandidate(memo.hold, p.observation.hold) {
			memo = holdObservation{}
		}
		p.priority = 2
		if p.observation.ready || memo.active {
			p.priority = 0
		} else if memo.attempted.IsZero() {
			p.priority = 1
		}
		p.next, p.attempted = p.observation.discoveryNext(memo), memo.attempted
		// Interrupted probes remain due, behind pods still waiting for a turn.
		if p.next.Before(p.attempted) {
			p.next = p.attempted
		}
	}
}

func (o holdObservation) discoveryNext(memo holdObservation) time.Time {
	if o.ready || memo.active {
		// Keep only actual failure backoff, measured from the completed attempt;
		// the old inactive 15s cadence must not postpone a Ready transition.
		if memo.backoff > 0 {
			backoff := memo.backoff
			if o.ready && !memo.ready {
				backoff = min(backoff, time.Second)
			}
			return memo.probed.Add(backoff)
		}
		return time.Time{}
	}
	return memo.next
}

func (e *Executor) deferHoldProbe(probe holdProbe, memo holdObservation, attempted bool) model.LiveHold {
	candidate := probe.observation
	if memo.workflow == "" {
		memo.workflow, memo.hold = candidate.workflow, candidate.hold
		memo.hold.AvailabilityUnknown = true
		memo.probeError = unavailable(nil)
		holdAvailability(&memo.hold, unavailable(nil))
	}
	if attempted {
		memo.attempted = candidate.attempted
	}
	e.holdMu.Lock()
	e.holdObservations[probe.key] = memo
	e.holdMu.Unlock()
	e.queue.AddAfter(candidate.workflow, time.Second)
	return memo.hold
}

func (o *holdObservation) discoveryInterval(wasActive bool) time.Duration {
	// A failed probe must not forget a confirmed hold or in-flight rerun.
	o.active = o.hold.State == "held" || o.hold.State == "rerunning" || o.hold.AvailabilityUnknown && wasActive
	if o.ready || o.active {
		return time.Second
	}
	return holdDiscoveryInterval
}

func (e *Executor) saveObservedHold(h model.LiveHold) {
	e.holdMu.Lock()
	defer e.holdMu.Unlock()
	for key, memo := range e.holdObservations {
		if sameHoldCandidate(memo.hold, h) {
			memo.hold, memo.published = h, h
			e.holdObservations[key] = memo
		}
	}
}

// A confirmed rerun ends the published hold; a held reply without a pending
// check refreshes its clock. Otherwise its state is unknown until observed.
func (e *Executor) refreshDispatchHold(h model.LiveHold, status holdFrame) {
	key := holdPodKey{uid: h.PodUID, restart: h.RestartCount}
	e.holdMu.Lock()
	defer e.holdMu.Unlock()
	memo := e.holdObservations[key]
	if !sameHoldCandidate(memo.published, h) || memo.published.Generation != h.Generation || memo.published.State != "held" {
		return
	}
	switch {
	case status.Type == "rerunning":
		memo.published.State, memo.published.Actionable = "rerunning", false
	case status.Type != "held" || status.Checking:
		memo.published = model.LiveHold{}
	case validHoldStatus(status):
		applyHoldClock(&memo.published, status)
	}
	e.holdObservations[key] = memo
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

func (e *Executor) publishHolds(holds []model.LiveHold) {
	for _, h := range holds {
		if !h.AvailabilityUnknown {
			h.HoldDeadline = time.Time{} // Live reads use the helper clock.
			e.saveObservedHold(h)
		}
	}
}
