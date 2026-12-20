package argojob

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/workflow/packer"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	kexec "k8s.io/client-go/util/exec"
)

// LiveHolds projects the observer's last result without executing in a Pod.
// History projections load the sealed admission only for native hold candidates.
func (e *Executor) LiveHolds(ctx context.Context, r stateport.Run) ([]model.LiveHold, error) {
	if r.Origin.NativeUID() == "" {
		return []model.LiveHold{}, nil
	}
	if e.config.Cache == nil {
		return nil, unavailable(nil)
	}
	if !slices.ContainsFunc(e.config.Cache.Pods(r.Origin.WorkflowName), heldPod) {
		return []model.LiveHold{}, nil
	}
	if r.Admission.RunID == "" {
		candidate, err := e.hasHoldCandidate(ctx, r.ID)
		if err != nil || !candidate {
			return []model.LiveHold{}, err
		}
		full, err := e.config.Runs.Run(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		r = full
	}
	b := runBinding(r.Admission, r.RepositoryID, nativebinding.Object{Namespace: r.Admission.Identity.Namespace, Name: r.Origin.WorkflowName, UID: r.Origin.NativeUID()})
	holds, err := e.observedHolds(ctx, b)
	if errors.As(err, new(ErrAbsent)) {
		return []model.LiveHold{}, nil
	}
	return holds, err
}

// Candidate membership is only a cheap read filter; the recorded binding and
// native attempt graph still fence the observer's memoized result.
func (e *Executor) hasHoldCandidate(ctx context.Context, id string) (bool, error) {
	if e.config.Cache == nil {
		return false, unavailable(nil)
	}
	name := nativebinding.WorkflowName(id)
	pods := e.config.Cache.Pods(name)
	if !slices.ContainsFunc(pods, heldPod) {
		return false, nil
	}
	w, ok := e.config.Cache.Workflow(name)
	if !ok {
		var err error
		w, err = e.config.Workflows.Get(ctx, name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, unavailable(err)
		}
	}
	w = w.DeepCopy()
	if err := packer.DecompressWorkflow(ctx, w); err != nil {
		return false, err
	}
	if err := e.hydrateHoldNodes(ctx, w); err != nil {
		return false, err
	}
	if len(holdCandidates(w, pods, id)) == 0 {
		return false, nil
	}
	return true, nil
}

func heldPod(p *core.Pod) bool {
	return p != nil && slices.ContainsFunc(p.Status.ContainerStatuses, func(c core.ContainerStatus) bool { return c.Name == "main" && c.State.Running != nil })
}
func holdArmed(w *wf.Workflow, n wf.NodeStatus) bool {
	_, limit := holdRetryDeclaration(w, n)
	return limit != ""
}

func holdRetryDeclaration(w *wf.Workflow, n wf.NodeStatus) (attempt, limit string) {
	t := nodeTemplate(w, n, admissioncontract.MaxNestingDepth)
	if t == nil {
		return "", ""
	}
	main := holdMain(t)
	if main == nil || !wrappedHoldCommand(main.Command) {
		return "", ""
	}
	if main.ReadinessProbe == nil || main.ReadinessProbe.Exec == nil || !slices.Equal(main.ReadinessProbe.Exec.Command, []string{holdBinary, "status", "--probe"}) {
		return "", ""
	}
	values := armedEnvironment(main)
	if values == nil {
		return "", ""
	}
	attempt, limit, reason := argoworkflow.HoldRetryControl(t.RetryStrategy)
	if reason != "" || values["OBERTH_HOLD_ATTEMPT"].Value != attempt || values["OBERTH_HOLD_LIMIT"].Value != limit {
		return "", ""
	}
	return attempt, limit
}

func wrappedHoldCommand(command []string) bool {
	return len(command) >= 4 && slices.Equal(command[:3], []string{holdBinary, "run", "--"})
}

func armedEnvironment(main *core.Container) map[string]core.EnvVar {
	values := map[string]core.EnvVar{}
	for _, v := range main.Env {
		if !strings.HasPrefix(v.Name, "OBERTH_HOLD_") {
			continue
		}
		if _, exists := values[v.Name]; exists {
			return nil
		}
		values[v.Name] = v
	}
	if values["OBERTH_HOLD_ATTEMPT"].ValueFrom != nil || values["OBERTH_HOLD_LIMIT"].ValueFrom != nil {
		return nil
	}
	uid := values["OBERTH_HOLD_POD_UID"].ValueFrom
	if uid == nil || uid.FieldRef == nil || uid.FieldRef.FieldPath != "metadata.uid" || values["OBERTH_HOLD_PROTOCOL"].Value != "3" {
		return nil
	}
	return values
}
func holdCandidates(w *wf.Workflow, pods []*core.Pod, run string) []model.LiveHold {
	out := []model.LiveHold{}
	paths := indexPaths(w)
	for _, n := range w.Status.Nodes {
		p := boundPod(w, n, pods)
		if p == nil || !heldPod(p) || !holdArmed(w, n) {
			continue
		}
		key, _ := holdPodIdentity(p)
		out = append(out, model.LiveHold{HeldNotice: model.HeldNotice{RunID: run, Step: paths[n.ID].name, NodeID: n.ID, PodUID: string(p.UID)}, PodName: p.Name, RestartCount: key.restart})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Step < out[j].Step })
	return out
}

// Holds performs fresh discovery for explicit patch operations. Run reads use
// LiveHolds; actions separately verify their selected Pod and generation.
func (e *Executor) Holds(ctx context.Context, b nativebinding.RunBinding) ([]model.LiveHold, error) {
	w, err := e.unpackedHold(ctx, b)
	if err != nil {
		return nil, err
	}
	out := holdCandidates(w, e.config.Cache.Pods(w.Name), b.RunID)
	live := out[:0]
	for _, h := range out {
		probe, cancel := context.WithTimeout(ctx, min(holdDiscoveryTimeout, e.config.ObservationTimeout))
		err := e.currentHold(probe, b, &h)
		cancel()
		if err == nil {
			_, err = e.holdEligibility(ctx, b, &h, offerSecretStep)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err != nil && !holdRefusal(err) && !h.AvailabilityUnknown {
			return nil, err
		}
		if !h.AvailabilityUnknown && h.State != "held" {
			continue
		}
		holdAvailability(&h, err)
		live = append(live, h)
	}
	return live, nil
}
func (e *Executor) queryHold(ctx context.Context, h *model.LiveHold) error {
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	return e.queryHoldStatus(ctx, h)
}

// queryHoldStatus uses the caller's per-exec deadline.
func (e *Executor) queryHoldStatus(ctx context.Context, h *model.LiveHold) error {
	out := &boundedOutput{limit: 1 << 20}
	err := e.execHold(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: []string{holdBinary, "status", "--pod-uid", h.PodUID}, Out: &boundedOutput{limit: 4096}, Err: out})
	if holdRefusal(err) {
		return err
	}
	var exit kexec.ExitError
	if errors.As(err, &exit) && exit.ExitStatus() == 122 {
		h.State = "closed"
		return nil
	}
	if err != nil {
		h.AvailabilityUnknown = true
		return holdStatusError(err)
	}
	status, _, ok := holdReply(out.body.Bytes())
	if !ok || !validHoldStatus(status) {
		e.config.Logger.Warn("hold status unavailable", "run", h.RunID, "pod", h.PodName, "valid_reply", ok)
		h.AvailabilityUnknown = true
		return nil
	}
	h.HeldSince, h.SecondsAfterOpen, h.RemainingMS, h.OpenedMS = status.HeldSince, status.TTL, status.RemainingMS, status.OpenedMS
	h.OpenBy = status.OpenBy
	h.Generation, h.State, h.Results, h.OriginalExit = status.Generation, status.Type, status.Results, status.OriginalExit
	h.TTLPaused, h.ClockReason, h.PatchOnly = status.TTLPaused, status.ClockReason, status.Reason == patchOnlyHoldReason
	h.CommandDurationMS = min(max(0, status.CommandDurationMS), admissioncontract.MaxHoldTTL.Milliseconds())
	status.Type = "refused"
	h.ReadinessError = holdActionError(holdInputRefusal(status, *h, status.OperationID))
	return nil
}

func validHoldStatus(status holdFrame) bool {
	return (status.Type == "held" || status.Type == "rerunning") && status.Generation > 0 && !status.HeldSince.IsZero() && admissioncontract.ValidHoldTTL(status.TTL) && status.RemainingMS >= 0
}

func (e *Executor) verifyHold(ctx context.Context, b nativebinding.RunBinding, h model.LiveHold) error {
	if h.RunID != b.RunID {
		return notHeld(nil)
	}
	w, err := e.unpackedHold(ctx, b)
	if err != nil {
		return err
	}
	p, err := e.config.Pods.Get(ctx, h.PodName, meta.GetOptions{})
	if apierrors.IsNotFound(err) || err == nil && p == nil {
		return changedHold("hold pod disappeared", err)
	}
	if err != nil {
		return err
	}
	n, ok := w.Status.Nodes[h.NodeID]
	if !ok || h.PodUID == "" || !holdBindingMatches(w, n, p, h) {
		return changedHold("hold pod changed", nil)
	}
	return nil
}
func holdBindingMatches(w *wf.Workflow, n wf.NodeStatus, p *core.Pod, h model.LiveHold) bool {
	return n.ID == h.NodeID && p.Name == h.PodName && string(p.UID) == h.PodUID && nodePath(w, n) == h.Step && podOwned(w, n, p) && holdArmed(w, n)
}

func (e *Executor) Abandon(ctx context.Context, b nativebinding.RunBinding, h model.LiveHold) error {
	if err := e.verifyHold(ctx, b, h); err != nil {
		return err
	}
	return e.releaseHold(ctx, h, "abandon")
}

func (e *Executor) releaseHold(ctx context.Context, h model.LiveHold, operation string) error {
	result, err := e.relayHold(ctx, h, ExecRequest{Command: holdOperation(h, "release", operation)}, DefaultExecOutput)
	if err != nil {
		return err
	}
	if result.ExitCode != 122 {
		return notHeld(nil)
	}
	return nil
}
func (e *Executor) reportHolds(ctx context.Context, t *tracking, graph holdDiscoveryGraph, pods []*core.Pod) (bool, error) {
	w := graph.workflow
	if w.Annotations[upstreamAttemptsAnnotation] == "" && !slices.ContainsFunc(t.plan.Entries, func(entry admissioncontract.PlanEntry) bool { return entry.HoldArmed }) {
		return true, nil
	}
	// Retain the initial backlog across receipt cooldown and failed hydration,
	// even when offloading removes the graph from the next observation.
	t.terminalHoldsPending = t.terminalHoldsPending || !e.terminalHoldsChecked(t, w, pods)
	if w.Status.OffloadNodeStatusVersion != "" {
		graph.workflow = w.DeepCopy()
	}
	ready, err := e.reportHoldReceipts(ctx, t, graph, pods)
	// Unchecked work blocks completion while its graph is readable. An unreadable
	// offloaded graph instead shares the bounded reporting-error grace.
	pending := t.terminalHoldsPending && graph.workflow.Status.OffloadNodeStatusVersion == ""
	return ready && !pending, err
}

// holdGraphNeeded says an offloaded node graph must be read: a hold is live,
// terminal evidence is unchecked, or a hold pause waits for its nodes to end.
func holdGraphNeeded(t *tracking, w *wf.Workflow, pods []*core.Pod) bool {
	return w.Status.OffloadNodeStatusVersion != "" && (slices.ContainsFunc(pods, heldPod) || t.terminalHoldsPending || w.Annotations[holdPauseAnnotation] != "" || pendingHoldPause(t))
}

func (e *Executor) reportHoldReceipts(ctx context.Context, t *tracking, graph holdDiscoveryGraph, pods []*core.Pod) (bool, error) {
	w := graph.workflow
	// Hold discovery must not make terminal evidence depend on a node reader.
	if holdGraphNeeded(t, w, pods) {
		if err := e.hydrateHoldNodes(ctx, w); err != nil {
			if e.config.Now().Before(t.holdReportRetryAt) {
				return !e.config.Now().Before(t.holdReportUntil), t.holdReportError
			}
			e.logError(ctx, t.binding.RunID, err)
			return e.holdReportRetry(t, err), err
		}
	}
	t.terminalHoldsPending = t.terminalHoldsPending || !e.terminalHoldsChecked(t, w, pods)
	// Receipt backoff must not delay discovery or the observer's read memo.
	holds, err := e.discoverHolds(ctx, t, graph, pods)
	if err != nil {
		return e.holdReportRetry(t, err), err
	}
	// Fence an attended hold before it becomes actionable in reads or wakes
	// a waiter. Receipt backoff does not postpone the execution decision.
	receiptPending := e.observeHoldBatch(ctx, t, holds)
	if pauseErr := e.steerHoldPause(ctx, t, w, heldPass{holds: holds, pods: pods, receiptPending: receiptPending}); pauseErr != nil {
		e.config.Logger.Warn("hold pause not changed", "run", t.binding.RunID, "workflow", w.Name, "error", pauseErr)
		e.queue.AddAfter(w.Name, time.Second)
		return false, nil
	}
	e.publishHolds(holds)
	if e.config.Now().Before(t.holdReportRetryAt) {
		return !e.config.Now().Before(t.holdReportUntil), t.holdReportError
	}
	if err := e.reportUpstreamCycles(ctx, t, w, holds); err != nil {
		e.logError(ctx, t.binding.RunID, err)
		return e.holdReportRetry(t, err), err
	}
	liveErr := e.reportLiveHolds(ctx, t, holds)
	pending, endedErr := e.reportEndedHolds(ctx, t, w, pods)
	t.terminalHoldsPending = pending
	err = errors.Join(liveErr, endedErr)
	if err != nil {
		e.logError(ctx, t.binding.RunID, err)
	}
	return e.holdReportRetry(t, err), err
}
func (e *Executor) observeHoldBatch(ctx context.Context, t *tracking, holds []model.LiveHold) []string {
	var receiptPending []string
	for i, h := range holds {
		if h.AvailabilityUnknown {
			continue
		}
		if h.State == "held" && e.observeHoldAvailability(ctx, t, &h) {
			receiptPending = append(receiptPending, h.NodeID)
		}
		// Freeze the journal deadline before listener and Workflow writes.
		h.HoldDeadline = h.OpenBy
		if h.HoldDeadline.IsZero() {
			h.HoldDeadline = e.config.Now().UTC().Add(time.Duration(max(0, h.RemainingMS)) * time.Millisecond)
		}
		e.timingHold(ctx, t, h)
		holds[i] = h
	}
	return receiptPending
}

func (e *Executor) reportLiveHolds(ctx context.Context, t *tracking, holds []model.LiveHold) error {
	var result error
	for _, h := range holds {
		if h.AvailabilityUnknown {
			continue
		}
		if err := e.config.Reporter.HoldResult(ctx, h); err != nil {
			result = errors.Join(result, err)
			continue
		}
		key := h.Step + "/" + h.NodeID + "/" + h.PodUID + "/" + strconv.FormatInt(h.Generation, 10)
		// Opening the journal entry wakes a waiter. Wait for eligibility so
		// the observer can fence the Workflow before offering the hold.
		if h.State != "held" || h.ResumePending() || t.holds[key] {
			continue
		}
		if err := e.config.Reporter.Held(ctx, h.Notice()); err == nil {
			t.holds[key] = true
		}
	}
	return result
}
func (e *Executor) reportEndedHolds(ctx context.Context, t *tracking, w *wf.Workflow, pods []*core.Pod) (bool, error) {
	var result error
	pending := false
	pass := terminalHoldScan{tracking: t, workflow: w, remaining: terminalHoldLookupAllowance}
	for _, n := range terminalHoldNodes(t, w) {
		key := terminalHoldIdentity(n)
		h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: t.binding.RunID, Step: nodePath(w, n), NodeID: n.ID}, State: "unknown"}
		if t.terminalHoldChecks[key].lostReported {
			h.State = "lost"
			result = errors.Join(result, e.reportLostHold(ctx, t, key, h))
			continue
		}
		if err := ctx.Err(); err != nil {
			return !e.terminalHoldsChecked(t, w, pods), errors.Join(result, err)
		}
		p := boundPod(w, n, pods)
		var deferred bool
		var err error
		if p == nil {
			p, deferred, err = e.terminalHoldPod(ctx, &pass, n)
		}
		pending = pending || deferred
		result = errors.Join(result, err)
		if deferred || err != nil {
			continue
		}
		if p == nil {
			h.State = "lost"
			result = errors.Join(result, e.reportLostHold(ctx, t, key, h))
			continue
		}
		h.PodUID, h.PodName = string(p.UID), p.Name
		readHoldResult(w, n, p, &h)
		result = errors.Join(result, e.config.Reporter.HoldResult(ctx, h))
	}
	if pending {
		e.queue.AddAfter(w.Name, terminalHoldPassInterval)
	}
	// Deferred refreshes retain their prior result; only unchecked identities
	// must delay the first terminal publication.
	return !e.terminalHoldsChecked(t, w, pods), result
}

// Absence is final without another Pod GET. Replay the receipt so a cycle
// accepted after an earlier report is also reconciled before the run finishes.
func (e *Executor) reportLostHold(ctx context.Context, t *tracking, key string, h model.LiveHold) error {
	if err := e.config.Reporter.HoldResult(ctx, h); err != nil {
		return err
	}
	check := t.terminalHoldChecks[key]
	check.lostReported = true
	if t.terminalHoldChecks == nil {
		t.terminalHoldChecks = map[string]terminalHoldCheck{}
	}
	t.terminalHoldChecks[key] = check
	return nil
}
