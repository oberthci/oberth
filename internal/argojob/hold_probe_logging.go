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
	message = strings.TrimPrefix(message, "failed to exec in container: ")
	switch message {
	case "context deadline exceeded":
		return holdProbeDeadline
	case "ttrpc: closed", "failed to load task: ttrpc: closed":
		return holdProbeAmbiguousEnd
	}
	phase, cause := holdProbeExecCause(message)
	if phase == "create exec" && cause == "ttrpc: closed" {
		return holdProbeAmbiguousEnd
	}
	if phase == "start exec" {
		cause = strings.TrimSuffix(cause, ": unknown")
	}
	for _, form := range heldRuntimeStateForms {
		if phase == form.phase && matchHoldProbeForm(cause, form.message) {
			return form.kind
		}
	}
	return holdProbeUnknown
}

func holdProbeExecCause(message string) (string, string) {
	for _, phase := range []string{"create exec", "start exec", "wait for process"} {
		if rest, ok := strings.CutPrefix(message, "failed to "+phase+" "); ok {
			if id, cause, ok := strings.Cut(rest, ": "); ok && id != "" {
				return phase, cause
			}
		}
	}
	return "", message
}

func matchHoldProbeForm(message, form string) bool {
	before, after, id := strings.Cut(form, "*")
	if !id {
		return message == form
	}
	return len(message) > len(before)+len(after) && strings.HasPrefix(message, before) && strings.HasSuffix(message, after)
}

// containerd v1.7.30: pkg/cri/server/container_execsync.go, container.go,
// services/tasks/local.go, runtime/v2/runc and pkg/process/*_state.go.
// Its runc v1.3.4 pin reports the OCI start failures in exec.go and libcontainer.
//
//nolint:gochecknoglobals // The probe classifier uses the fixed forms from the pinned runtime.
var heldRuntimeStateForms = [...]struct {
	phase, message string
	kind           holdProbeFailureKind
}{
	{"", "container is in CONTAINER_CREATED state", holdProbeMissingTask},
	{"", "container is in CONTAINER_EXITED state", holdProbeMissingTask},
	{"", "container is in CONTAINER_UNKNOWN state", holdProbeMissingTask},
	{"", `failed to find container "*" in store: not found`, holdProbeMissingTask},
	{"", `failed to get container spec: container "*": not found`, holdProbeMissingTask},
	{"", "failed to load task: no running task found: not found", holdProbeMissingTask},
	{"", "failed to load task: no running task found: task * not found", holdProbeAmbiguousEnd},
	{"create exec", "task * not found", holdProbeMissingTask},
	{"create exec", "container not created: not found", holdProbeMissingTask},
	{"create exec", "cannot exec in a created state", holdProbeMissingTask},
	{"create exec", "cannot exec in a paused state", holdProbeMissingTask},
	{"create exec", "cannot exec in a stopped state", holdProbeMissingTask},
	{"create exec", "cannot exec in a deleted state", holdProbeMissingTask},
	{"wait for process", "task * not found", holdProbeMissingTask},
	{"wait for process", "container not created: not found", holdProbeMissingTask},
	{"wait for process", "process does not exist *: not found", holdProbeMissingTask},
	{"start exec", "task * not found", holdProbeMissingTask},
	{"start exec", "container not created: not found", holdProbeMissingTask},
	{"start exec", "process does not exist *: not found", holdProbeMissingTask},
	{"start exec", "container * init process is not running: failed precondition", holdProbeMissingTask},
	{"start exec", "cannot start a stopped process", holdProbeMissingTask},
	{"start exec", "cannot start a deleted process", holdProbeMissingTask},
	{"start exec", "OCI runtime exec failed: exec failed: cannot exec in a stopped container", holdProbeMissingTask},
	{"start exec", "OCI runtime exec failed: exec failed: cannot exec in a paused container (use --ignore-paused to override)", holdProbeMissingTask},
	{"start exec", "OCI runtime exec failed: exec failed: container does not exist", holdProbeMissingTask},
	{"start exec", "OCI runtime exec failed: exec failed: container not running", holdProbeMissingTask},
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
