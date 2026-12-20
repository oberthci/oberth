package argojob

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	kexec "k8s.io/client-go/util/exec"
)

func (e *Executor) queryHoldProbe(ctx context.Context, attempt *holdProbe, previous holdObservation) (error, bool) {
	h := &attempt.observation.hold
	timeout := errors.New("hold probe timeout")
	probe, cancel := context.WithTimeoutCause(ctx, min(holdDiscoveryTimeout, e.config.ObservationTimeout), timeout)
	defer cancel()
	err := e.queryHoldStatus(probe, h)
	// Apply every completed result. For errors, the first cancellation wins,
	// even if exec returns after both its own and the parent's deadlines.
	cutoff := err != nil && ctx.Err() != nil && !errors.Is(context.Cause(probe), timeout)
	if err != nil && (!cutoff || !errors.Is(err, ctx.Err())) {
		kind := holdProbeFailure(err)
		var evidence probeEndEvidence
		if kind != holdProbeUnknown {
			failed := *attempt
			failed.observation.hold.Generation = previous.logGeneration
			failed.observation.hold.RestartCount = attempt.key.restart
			failed.observation.logRerunning = previous.logRerunning
			evidence = e.probeCandidateState(ctx, probe, failed, kind)
		}
		switch {
		case endedHoldContainer(err), evidence == probeEndConfirmed:
			e.config.Logger.DebugContext(ctx, "hold probe container ended", "run_id", h.RunID, "pod", h.PodName, "cause", cmp.Or(errors.Unwrap(err), err))
		case kind == holdProbeDeadline && errors.Is(context.Cause(probe), timeout) && withinHoldProbeGrace(previous, e.config.Now()):
			e.config.Logger.DebugContext(ctx, "hold probe budget expired", "run_id", h.RunID, "pod", h.PodName)
		case unconfirmedProbeEnd(previous, kind, evidence, e.config.Now()):
			e.config.Logger.DebugContext(ctx, "hold probe end unconfirmed", "run_id", h.RunID, "pod", h.PodName, "cause", errors.Join(err, errors.Unwrap(err)))
		default:
			e.logError(ctx, h.RunID, errors.Join(err, errors.Unwrap(err)))
		}
	}
	return err, cutoff
}

// Even a fresh Running read can lag an ending container. Use one discovery
// interval, without extending it on repeated failures.
func unconfirmedProbeEnd(previous holdObservation, kind holdProbeFailureKind, evidence probeEndEvidence, now time.Time) bool {
	return (kind == holdProbeAmbiguousEnd || kind == holdProbeMissingTask || evidence == probeEndGraphChanged) &&
		withinHoldProbeGrace(previous, now)
}

func withinHoldProbeGrace(previous holdObservation, now time.Time) bool {
	return previous.failedSince.IsZero() || now.Before(previous.failedSince.Add(holdDiscoveryInterval))
}

func holdProbeFailureSince(previous holdObservation, err error, now time.Time) time.Time {
	if err == nil {
		return time.Time{}
	}
	if previous.failedSince.IsZero() {
		return now
	}
	return previous.failedSince
}

type probeEndEvidence int

const (
	probeEndUnknown probeEndEvidence = iota
	probeEndConfirmed
	probeEndGraphChanged
)

func (e *Executor) probeCandidateState(ctx, probe context.Context, attempt holdProbe, kind holdProbeFailureKind) probeEndEvidence {
	pod, state, err := e.freshProbeMainState(probe, attempt)
	if pod == nil {
		return probeEndUnknown
	}
	if apierrors.IsNotFound(err) {
		if kind != holdProbeDeadline {
			return probeEndConfirmed
		}
		// With no remembered hold, disappearance alone is insufficient.
		terminated := attempt.observation.hold.Generation > 0
		return e.recordedProbeEnd(probe, attempt, probeMainEnd{pod: pod, terminated: terminated, kind: kind})
	}
	if err != nil {
		return probeEndUnknown
	}
	terminated := state.Terminated != nil
	if terminated && (kind != holdProbeDeadline || ctx.Err() == context.Canceled) {
		return probeEndConfirmed
	}
	return e.recordedProbeEnd(probe, attempt, probeMainEnd{pod: pod, terminated: terminated, kind: kind})
}

// Read fresh informer facts after exec. The API read shares the exec deadline.
func (e *Executor) freshProbeMainState(ctx context.Context, attempt holdProbe) (*core.Pod, core.ContainerState, error) {
	if e.config.Cache == nil {
		return nil, core.ContainerState{}, nil
	}
	h, w := attempt.observation.hold, attempt.graph.workflow
	var pod *core.Pod
	var state core.ContainerState
	for _, current := range e.config.Cache.Pods(attempt.observation.workflow) {
		if main, ok := probeMainState(current, attempt.key); ok {
			pod, state = current, main
			continue
		}
		if current != nil && (current.Name == h.PodName || w != nil && podOwned(w, w.Status.Nodes[h.NodeID], current)) {
			return nil, core.ContainerState{}, nil
		}
	}
	if pod != nil && state.Running == nil {
		return pod, state, nil
	}
	// The snapshot still binds receipts after cache deletion. Its main state
	// cannot substitute for a fresh read.
	return e.refreshProbeMain(ctx, attempt, cmp.Or(pod, attempt.pod), state)
}

func (e *Executor) refreshProbeMain(ctx context.Context, attempt holdProbe, pod *core.Pod, state core.ContainerState) (*core.Pod, core.ContainerState, error) {
	if pod == nil || ctx.Err() != nil {
		return pod, state, nil
	}
	fresh, err := e.config.Pods.Get(ctx, attempt.observation.hold.PodName, meta.GetOptions{})
	if err != nil {
		return pod, state, err
	}
	state, ok := probeMainState(fresh, attempt.key)
	if !ok {
		return nil, core.ContainerState{}, nil
	}
	return fresh, state, nil
}

func probeMainState(p *core.Pod, key holdPodKey) (core.ContainerState, bool) {
	if p == nil {
		return core.ContainerState{}, false
	}
	observed, _ := holdPodIdentity(p)
	if observed != key {
		return core.ContainerState{}, false
	}
	for _, c := range p.Status.ContainerStatuses {
		if c.Name == "main" {
			return c.State, true
		}
	}
	return core.ContainerState{}, false
}

type holdProbeFailureKind int

const (
	holdProbeUnknown holdProbeFailureKind = iota
	holdProbeAmbiguousEnd
	holdProbeMissingTask
	holdProbeDeadline
)

func holdProbeFailure(err error) holdProbeFailureKind {
	if holdRefusal(err) {
		return holdProbeUnknown
	}
	var status apierrors.APIStatus
	if errors.As(err, &status) && !apierrors.IsInternalError(err) {
		return holdProbeUnknown
	}
	var exit kexec.ExitError
	if errors.As(err, &exit) {
		if exit.Exited() && (exit.ExitStatus() == 137 || exit.ExitStatus() == 143) {
			return holdProbeAmbiguousEnd
		}
		return holdProbeUnknown
	}
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		message := strings.TrimPrefix(cause.Error(), "Internal error occurred: ")
		message = strings.TrimPrefix(message, "error executing command in container: ")
		if kind := holdProbeFailureMessage(message); kind != holdProbeUnknown {
			return kind
		}
	}
	return holdProbeUnknown
}

func holdProbeFailureMessage(message string) holdProbeFailureKind {
	const loadPrefix = "failed to load task: no running task found: "
	const createPrefix = "failed to create exec "
	message = strings.TrimPrefix(message, "failed to exec in container: ")
	kind := holdProbeAmbiguousEnd
	switch {
	case message == "context deadline exceeded":
		return holdProbeDeadline
	case message == loadPrefix+"not found":
		return holdProbeMissingTask
	case message == "ttrpc: closed", message == "failed to load task: ttrpc: closed":
		return holdProbeAmbiguousEnd
	case strings.HasPrefix(message, loadPrefix):
		message = strings.TrimPrefix(message, loadPrefix)
	case strings.HasPrefix(message, createPrefix):
		exec, tail, ok := strings.Cut(strings.TrimPrefix(message, createPrefix), ": ")
		if !ok || exec == "" {
			return holdProbeUnknown
		}
		if tail == "cannot exec in a deleted state" {
			return holdProbeMissingTask
		}
		if tail == "ttrpc: closed" {
			return holdProbeAmbiguousEnd
		}
		message, kind = tail, holdProbeMissingTask
	default:
		return holdProbeUnknown
	}
	if holdProbeTaskNotFound(message) {
		return kind
	}
	return holdProbeUnknown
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

func holdProbeTaskNotFound(message string) bool {
	const prefix, suffix = "task ", " not found"
	return strings.HasPrefix(message, prefix) && strings.HasSuffix(message, suffix) && len(message) > len(prefix)+len(suffix)
}
