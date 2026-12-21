package argojob

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

// inPodSteps also reports whether a secret step would run in or after the repair;
// the caller decides who may let it run.
func inPodSteps(plan admissioncontract.Plan, steps []stepmodel.RunStep, held model.LiveHold) ([]string, []string, bool, error) {
	carried, remaining, secret := []string{}, []string{}, false
	for _, s := range steps {
		if s.Status == stepmodel.StepPassed && !resumeWorkflowHook(s.Path) {
			carried = append(carried, s.Path)
			continue
		}
		remaining = append(remaining, s.Path)
		i := slices.IndexFunc(plan.Entries, func(e admissioncontract.PlanEntry) bool { return e.Path == s.Path })
		if i < 0 {
			return nil, nil, false, resumeRefusal(ReasonResumeUnsafe, "eligibility unresolved")
		}
		if err := inPodRemainingEntry(plan.Entries[i], held); err != nil {
			return nil, nil, false, err
		}
		secret = secret || laterSecretStep(plan.Entries[i])
	}
	if !slices.Contains(remaining, held.Step) {
		return nil, nil, false, resumeRefusal(ReasonResumeStart, "held step not in remaining set")
	}
	return carried, remaining, secret, nil
}

// laterSecretStep is a secret or credential step that runs after a repair; the
// held step reruns with the patch, so a patch-only secret step counts too.
func laterSecretStep(e admissioncontract.PlanEntry) bool {
	return e.SecretRoute || e.CredentialIntent
}

func inPodRemainingEntry(e admissioncontract.PlanEntry, held model.LiveHold) error {
	if e.Dynamic {
		return resumeRefusal(ReasonResumeUnsafe, "eligibility unresolved")
	}
	if e.Path == held.Step && e.ResultConsumed {
		return resumeRefusal("result consumed", "outputs.result would mix failed and fixed output")
	}
	if e.Path == held.Step && (!e.HoldArmed || !e.HoldEligible) {
		return resumeRefusal("held step cannot resume", "hold is ineligible")
	}
	return nil
}

func inPodSecretRefusal() error {
	e := publicerr.New(publicerr.InvalidTransition, model.HoldSecretStepReason, model.HoldAbandonRemedy, nil)
	e.Detail = "A secret step runs after this one; push the fix in a commit for a full run."
	return e
}

// secretStepRepair lets a repair run a secret step only when the caller
// may push to the run's ref. A request without that check is refused.
func secretStepRepair(ctx context.Context, pushRight func(context.Context) error) error {
	if pushRight == nil {
		return inPodSecretRefusal()
	}
	if err := pushRight(ctx); err != nil {
		// The push check names its own remedy; others may still repair the hold.
		return &holdRecoveryError{err, holdRelease}
	}
	return nil
}

// offerSecretStep offers a hold before a secret step in notices and lists;
// each exec and resume then checks its own caller.
func offerSecretStep(context.Context) error { return nil }

func inPodWindow(w *wf.Workflow, pods []*core.Pod, h model.LiveHold) error {
	switch {
	case w.DeletionTimestamp != nil:
		return resumeRefusal(ReasonResumeStart, "Workflow is being deleted")
	case w.Spec.Shutdown != "":
		return resumeRefusal(ReasonResumeStart, "Workflow is shutting down: "+string(w.Spec.Shutdown))
	case workflowExitStarted(w) && !inWorkflowExit(w, h.NodeID):
		return resumeRefusal(ReasonResumeStart, "Workflow exit handler has started")
	case workspaceDeleted(w):
		return resumeRefusal(ReasonResumeStart, "workspace volumes were deleted at completion")
	case w.Status.Phase != wf.WorkflowRunning:
		return resumeRefusal(ReasonResumeStart, "Workflow phase is "+string(w.Status.Phase))
	case w.Status.OffloadNodeStatusVersion != "":
		return resumeRefusal(ReasonResumeStart, "node status offloaded by Argo; nodes unavailable")
	}
	// OriginalExit is diagnostic metadata, not evidence that the hold is live.
	// Older helpers can omit it; the current receipt and native attempt fence
	// exec, patch and rerun independently of the failed command's exit status.
	if w.Status.Nodes[h.NodeID].Phase == wf.NodePending {
		return retryHoldRefusal("starting", "native node is Pending")
	}
	p, err := liveHeldPod(w, pods, h)
	if err != nil {
		return err
	}
	if !inPodAttemptMatches(w, p, h) {
		return retryHoldRefusal(ReasonResumeStart, "held attempt changed")
	}
	return nil
}

func workflowExitStarted(w *wf.Workflow) bool {
	for _, n := range w.Status.Nodes {
		if n.Name == w.Name+".onExit" {
			return true
		}
	}
	return false
}

// inWorkflowExit reports whether the held node belongs to the workflow exit
// tree. Main-tree holds stop at the exit handler; exit-tree holds can only
// exist after it starts, and admission ordered them for that.
func inWorkflowExit(w *wf.Workflow, id string) bool {
	exit := w.Name + ".onExit"
	name := w.Status.Nodes[id].Name
	return name == exit || strings.HasPrefix(name, exit+".") || strings.HasPrefix(name, exit+"[")
}

func liveHeldPod(w *wf.Workflow, pods []*core.Pod, h model.LiveHold) (*core.Pod, error) {
	var heldPodObject *core.Pod
	for _, p := range pods {
		if !controlledBy(w, p) {
			return nil, ownership(nil)
		}
		if string(p.UID) == h.PodUID && p.Name == h.PodName {
			if p.DeletionTimestamp != nil {
				return nil, retryHoldRefusal(ReasonResumeStart, "Pod is being deleted")
			}
			heldPodObject = p
			continue
		}
	}
	return heldPodObject, nil
}

func inPodAttemptMatches(w *wf.Workflow, p *core.Pod, h model.LiveHold) bool {
	n, exists := w.Status.Nodes[h.NodeID]
	return exists && p != nil && p.Status.Phase == core.PodRunning && heldPod(p) && holdArmed(w, n) && podOwned(w, n, p) && nodePath(w, n) == h.Step && n.Phase == wf.NodeRunning
}

func inPodDeadline(w *wf.Workflow, pods []*core.Pod, h model.LiveHold, now time.Time) (int64, bool) {
	var deadline time.Time
	add := func(start time.Time, seconds *int64) {
		if seconds == nil || start.IsZero() {
			return
		}
		d := start.Add(time.Duration(*seconds) * time.Second)
		if deadline.IsZero() || d.Before(deadline) {
			deadline = d
		}
	}
	add(w.Status.StartedAt.Time, w.Spec.ActiveDeadlineSeconds)
	for _, p := range pods {
		if string(p.UID) == h.PodUID && p.Status.StartTime != nil {
			add(p.Status.StartTime.Time, p.Spec.ActiveDeadlineSeconds)
		}
	}
	if deadline.IsZero() {
		return -1, false
	}
	left := max(int64(0), deadline.Sub(now).Milliseconds())
	n := w.Status.Nodes[h.NodeID]
	// Reserve one second for a minimal fix, plus the observed command duration.
	// Native deadlines keep running even while the helper's idle TTL is paused.
	// Older helpers omit duration at every generation; conservatively reserve
	// elapsed time since native start, including any earlier holds.
	budget := time.Second.Milliseconds()
	if h.CommandDurationMS > 0 {
		budget += h.CommandDurationMS
	} else if !n.StartedAt.IsZero() {
		budget += max(int64(0), h.HeldSince.Sub(n.StartedAt.Time).Milliseconds())
	}
	return left, left < budget
}

func (e *Executor) heldReceipts(ctx context.Context, id string, in ResumeInput, held model.LiveHold) error {
	if e.config.Progress == nil {
		return resumeRefusal(ReasonResumeStart, "durable attempt receipts unavailable")
	}
	nodes, err := e.config.Progress.Nodes(ctx, id)
	if err != nil {
		return err
	}
	holds, err := e.currentRunHolds(ctx, in, held)
	if err != nil {
		return err
	}
	receipts := nativeSiblingHoldReceipts(in.Workflow, in.Pods)
	waiting := inPodNativeReceipts(in.Workflow, nodes, holds, receipts)
	if waiting != nil && !holdWaiting(waiting) {
		return waiting
	}
	if err = inPodReceipts(in.Pods, nodes, holds, receipts); err != nil {
		return err
	}
	return waiting
}

// A running main container is a candidate; only its current receipt establishes a hold.
func (e *Executor) currentRunHolds(ctx context.Context, in ResumeInput, held model.LiveHold) ([]model.LiveHold, error) {
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	holds := []model.LiveHold{held}
	for _, h := range holdCandidates(in.Workflow, in.Pods, held.RunID) {
		if h.PodUID == held.PodUID {
			continue
		}
		p := boundPod(in.Workflow, in.Workflow.Status.Nodes[h.NodeID], in.Pods)
		if p.DeletionTimestamp != nil || p.Status.Phase != core.PodRunning || in.Workflow.Status.Nodes[h.NodeID].Phase != wf.NodeRunning {
			continue
		}
		var err error
		if in.holdSnapshot {
			h, err = e.cachedHold(p, h, false)
		} else {
			err = e.querySiblingHold(ctx, &h)
		}
		// A completed but unreadable reply has the same meaning in an observer
		// snapshot and a fresh action check. Transport failures remain isolated.
		if err == nil && h.AvailabilityUnknown {
			return nil, resumeFinishing(fmt.Sprintf("Sibling step %s hold status unavailable", h.Step))
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !h.AvailabilityUnknown && h.State == "held" {
			holds = append(holds, h)
		}
	}
	return holds, nil
}

func (e *Executor) querySiblingHold(ctx context.Context, h *model.LiveHold) error {
	ctx, cancel := context.WithTimeout(ctx, min(holdDiscoveryTimeout, e.config.ObservationTimeout))
	defer cancel()
	return e.queryHold(ctx, h)
}

// An exact final helper output can reach Argo before the progress writer
// saves the sibling's final node row.
func nativeSiblingHoldReceipts(w *wf.Workflow, pods []*core.Pod) map[string]string {
	receipts := map[string]string{}
	for id, n := range w.Status.Nodes {
		if n.Type != wf.NodeTypePod || !n.Phase.Completed() || n.Outputs == nil || !holdArmed(w, n) {
			continue
		}
		p := boundPod(w, n, pods)
		if p != nil && timingRestart(p, "main") == 0 && assistDecided(w, n, string(p.UID)) {
			receipts[id] = string(p.UID)
		}
	}
	return receipts
}

func inPodReceipts(pods []*core.Pod, nodes []stateport.Node, holds []model.LiveHold, receipts map[string]string) error {
	waiting := false
	nativePods := slices.Collect(maps.Values(receipts))
	for _, p := range pods {
		if p.DeletionTimestamp == nil && slices.ContainsFunc(holds, func(h model.LiveHold) bool { return h.PodUID == string(p.UID) }) {
			continue
		}
		if p.Status.Phase != core.PodSucceeded && p.Status.Phase != core.PodFailed {
			if p.Status.Phase != core.PodRunning && p.Status.Phase != core.PodPending {
				return resumeFinishing(fmt.Sprintf("Pod %s is not running or finished", p.Name))
			}
			waiting = true
			continue
		}
		if !siblingPodReceipt(string(p.UID), nativePods, nodes) {
			return resumeFinishing(fmt.Sprintf("Pod %s has no durable final receipt", p.Name))
		}
		if p.DeletionTimestamp != nil {
			waiting = true
		}
	}
	return siblingWait(waiting)
}

func siblingPodReceipt(uid string, nativePods []string, nodes []stateport.Node) bool {
	return slices.Contains(nativePods, uid) || slices.ContainsFunc(nodes, func(n stateport.Node) bool {
		return n.PodUID == uid && (n.Status == stepmodel.StepPassed || n.Status == stepmodel.StepFailed)
	})
}

func inPodNativeReceipts(w *wf.Workflow, nodes []stateport.Node, holds []model.LiveHold, receipts map[string]string) error {
	waiting := false
	// A fixed order names the same sibling on every read.
	for _, id := range slices.Sorted(maps.Keys(w.Status.Nodes)) {
		n := w.Status.Nodes[id]
		if n.Type != wf.NodeTypePod || slices.ContainsFunc(holds, func(h model.LiveHold) bool { return h.NodeID == n.ID }) {
			continue
		}
		if !n.Phase.Fulfilled(nil) {
			if n.Phase != wf.NodeRunning && n.Phase != wf.NodePending {
				return resumeFinishing(fmt.Sprintf("Sibling step %s native attempt state is unresolved", nodePath(w, n)))
			}
			waiting = true
			continue
		}
		if receipts[id] == "" && !slices.ContainsFunc(nodes, func(saved stateport.Node) bool { return saved.NodeID == n.ID && nodeReceiptEnded(saved) }) {
			return resumeFinishing(fmt.Sprintf("Sibling step %s has no durable final receipt", nodePath(w, n)))
		}
	}
	return siblingWait(waiting)
}

func nodeReceiptEnded(n stateport.Node) bool {
	return n.Status == stepmodel.StepPassed || n.Status == stepmodel.StepFailed || n.Status == stepmodel.StepSkipped
}
