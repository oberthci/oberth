package argojob

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	kexec "k8s.io/client-go/util/exec"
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
	workflow   string
	hold       model.LiveHold
	published  model.LiveHold // Reader snapshot; held receipts require eligibility first.
	probeError error          // Distinguishes transport failure from an unreadable successful reply.
	next       time.Time
	ready      bool
	active     bool
	backoff    time.Duration
	probed     time.Time // Last completed probe; shared cutoffs do not move backoff.
	attempted  time.Time // Includes interrupted attempts, for fair worker ordering.
}

type holdProbe struct {
	index       int
	key         holdPodKey
	observation holdObservation
	next        time.Time
	attempted   time.Time
	priority    int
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
	for _, h := range holdCandidates(w, pods, b.RunID) {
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

// Discover every candidate before checking eligibility, so sibling checks share
// this observation rather than multiplying status execs for parallel holds.
func (e *Executor) discoverHolds(ctx context.Context, t *tracking, w *wf.Workflow, pods []*core.Pod) ([]model.LiveHold, error) {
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
		probes = append(probes, holdProbe{index: i, key: key, observation: holdObservation{workflow: w.Name, hold: h, ready: ready}})
	}
	for key, memo := range e.holdObservations {
		if memo.workflow == w.Name && !active[key] {
			delete(e.holdObservations, key)
		}
	}
	e.holdMu.Unlock()
	e.probeHolds(ctx, holds, probes)
	return holds, nil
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
				holds[probe.index] = e.discoverHold(ctx, batch, probe.observation, probe.key)
			}
		})
	}
	workers.Wait()
}

func (e *Executor) discoverHold(ctx, batch context.Context, candidate holdObservation, key holdPodKey) model.LiveHold {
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
		return e.deferHoldProbe(holdProbe{key: key, observation: candidate}, memo, false)
	}
	candidate.attempted = now
	err, cutoff := e.queryHoldProbe(ctx, &candidate.hold, memo)
	if cutoff {
		// A shared cutoff is scheduling pressure, not evidence of a pod failure.
		return e.deferHoldProbe(holdProbe{key: key, observation: candidate}, memo, true)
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
	candidate.next = candidate.probed.Add(interval)
	e.saveHoldProbe(key, candidate, memo)
	e.queue.AddAfter(candidate.workflow, interval)
	return candidate.hold
}

func (e *Executor) saveHoldProbe(key holdPodKey, candidate, memo holdObservation) {
	// Sibling eligibility uses the raw receipt. Readers keep the last complete
	// snapshot until observeLiveHold computes and publishes the new eligibility.
	candidate.published = memo.published
	if candidate.hold.State != "held" || candidate.hold.AvailabilityUnknown {
		candidate.published = candidate.hold
	}
	e.holdMu.Lock()
	e.holdObservations[key] = candidate
	e.holdMu.Unlock()
}

func (e *Executor) queryHoldProbe(ctx context.Context, h *model.LiveHold, previous holdObservation) (error, bool) {
	timeout := errors.New("hold probe timeout")
	probe, cancel := context.WithTimeoutCause(ctx, min(holdDiscoveryTimeout, e.config.ObservationTimeout), timeout)
	defer cancel()
	err := e.queryHoldStatus(probe, h)
	// Apply every completed result. For errors, the first cancellation wins,
	// even if exec returns after both its own and the parent's deadlines.
	cutoff := err != nil && ctx.Err() != nil && !errors.Is(context.Cause(probe), timeout)
	if err != nil && (!cutoff || !errors.Is(err, ctx.Err())) {
		switch {
		case endedHoldContainer(err):
			e.config.Logger.DebugContext(ctx, "hold probe container ended", "run_id", h.RunID, "pod", h.PodName, "cause", err)
		case (previous.probed.IsZero() || previous.probeError == nil) && ambiguousHoldProbeEnd(err):
			e.config.Logger.DebugContext(ctx, "hold probe end unconfirmed", "run_id", h.RunID, "pod", h.PodName, "cause", errors.Join(err, errors.Unwrap(err)))
		default:
			e.logError(ctx, h.RunID, errors.Join(err, errors.Unwrap(err)))
		}
	}
	return err, cutoff
}

func ambiguousHoldProbeEnd(err error) bool {
	if holdRefusal(err) {
		return false
	}
	var status apierrors.APIStatus
	if errors.As(err, &status) && !apierrors.IsInternalError(err) {
		return false
	}
	var exit kexec.ExitError
	if errors.As(err, &exit) {
		return exit.Exited() && (exit.ExitStatus() == 137 || exit.ExitStatus() == 143)
	}
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		message := strings.TrimPrefix(cause.Error(), "Internal error occurred: ")
		message = strings.TrimPrefix(message, "error executing command in container: ")
		if ambiguousHoldProbeMessage(message) {
			return true
		}
	}
	return false
}

func ambiguousHoldProbeMessage(message string) bool {
	const loadPrefix = "failed to load task: no running task found: "
	const createPrefix = "failed to create exec "
	const prefix, suffix = "task ", " not found"
	message = strings.TrimPrefix(message, "failed to exec in container: ")
	switch {
	case message == "ttrpc: closed", message == "failed to load task: ttrpc: closed":
		return true
	case strings.HasPrefix(message, loadPrefix):
		message = strings.TrimPrefix(message, loadPrefix)
	case strings.HasPrefix(message, createPrefix):
		exec, tail, ok := strings.Cut(strings.TrimPrefix(message, createPrefix), ": ")
		if !ok || exec == "" {
			return false
		}
		if tail == "ttrpc: closed" {
			return true
		}
		message = tail
	default:
		return false
	}
	return strings.HasPrefix(message, prefix) && strings.HasSuffix(message, suffix) && len(message) > len(prefix)+len(suffix)
}

// A stale running Pod can outlive main. Keep other exec failures actionable.
func endedHoldContainer(err error) bool {
	var status apierrors.APIStatus
	if errors.As(err, &status) && !apierrors.IsBadRequest(err) {
		return false
	}
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		switch strings.TrimPrefix(cause.Error(), "unable to upgrade connection: ") {
		case `container not found ("main")`,
			"cannot exec into a container in a completed pod; current phase is Succeeded",
			"cannot exec into a container in a completed pod; current phase is Failed":
			return true
		}
	}
	return false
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
			memo.hold, memo.published = h, h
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

func (e *Executor) rememberHolds(ctx context.Context, t *tracking, holds []model.LiveHold) {
	for _, h := range holds {
		if !h.AvailabilityUnknown {
			e.observeLiveHold(ctx, t, h)
		}
	}
}
