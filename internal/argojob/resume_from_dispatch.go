package argojob

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/workflow/packer"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
)

const upstreamRetryAnnotation = "oberth.ci/upstream-retry"

// A native pause fences Pod replacement. This receipt also lets an identically
// scoped request finish cleanup interrupted by a transport or server failure.
type upstreamRetry struct {
	FromStep, Operation string
	Hold                model.HeldNotice
	Pods                []ResumePod
}

func upstreamRetryChanges(ctx context.Context, w, retry *wf.Workflow, pending upstreamRetry) ([]map[string]any, error) {
	if err := packer.CompressWorkflowIfNeeded(ctx, retry); err != nil {
		return nil, resumeRefusal(reasonResumeTooLarge, err.Error())
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		return nil, err
	}
	if len(raw) > 16<<10 {
		return nil, resumeRefusal("upstream retry too large", "native dispatch receipt exceeds bound")
	}
	annotations := maps.Clone(retry.Annotations)
	annotations[upstreamRetryAnnotation] = string(raw)
	dropPausedHold(annotations, pending.Hold.NodeID)
	return []map[string]any{
		{"op": "add", "path": "/spec/suspend", "value": true},
		{"op": "add", "path": "/status", "value": retry.Status},
		{"op": "add", "path": "/metadata/annotations", "value": annotations},
	}, nil
}

func (e *Executor) patchUpstream(ctx context.Context, w *wf.Workflow, changes []map[string]any) (*wf.Workflow, error) {
	ops := []map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": w.UID},
		{"op": "test", "path": "/metadata/resourceVersion", "value": w.ResourceVersion},
	}
	body, err := json.Marshal(append(ops, changes...))
	if err != nil {
		return nil, err
	}
	return e.config.Workflows.Patch(ctx, PatchRequest{Name: w.Name, Body: body})
}

// ContinueHoldResume never plans or repeats a retry. It completes Pod cleanup
// and releases the native pause for the already accepted operation only.
func (e *Executor) ContinueHoldResume(ctx context.Context, q HoldResumeRequest) (int64, bool, error) {
	if _, busy := e.holdResumes.LoadOrStore(q.Binding.RunID, struct{}{}); busy {
		return 0, true, holdActionError(resumeFinishing("another resume is in progress"))
	}
	defer e.holdResumes.Delete(q.Binding.RunID)
	w, err := e.config.Workflows.Get(ctx, q.Binding.Workflow.Name, meta.GetOptions{})
	if err != nil {
		return 0, false, err
	}
	if err = verifyWorkflow(q.Binding, w); err != nil {
		return 0, false, err
	}
	raw := w.Annotations[upstreamRetryAnnotation]
	if raw == "" {
		return 0, false, nil
	}
	pending, err := decodeUpstreamRetry(raw, q)
	if err != nil {
		return 0, true, err
	}
	h := pending.Hold
	c, err := e.config.Runs.AssistCycle(ctx, upstreamCycle(q, h))
	if err != nil {
		return 0, true, err
	}
	if pending.Operation != fmt.Sprintf("cycle-%d", c.Sequence) || c.Actor == "" {
		return 0, true, ownership(nil)
	}
	return c.Sequence, true, e.finishUpstreamRetry(ctx, q.Binding, w, pending)
}

func (e *Executor) finishUpstreamRetry(ctx context.Context, b nativebinding.RunBinding, w *wf.Workflow, pending upstreamRetry) error {
	r, err := e.config.Runs.Run(ctx, b.RunID)
	if err != nil {
		return err
	}
	if err = e.checkUpstreamPause(r, w); err != nil {
		return err
	}
	if err = e.holdReleaseReadiness(ctx, b, model.LiveHold{HeldNotice: pending.Hold}); err != nil {
		return err
	}
	if err = e.openUpstreamAttempts(ctx, b.RunID, w, pending); err != nil {
		return pendingUpstream(err)
	}
	if err = e.cleanupUpstreamPods(ctx, w, pending.Pods); err != nil {
		return err
	}
	return e.releaseUpstreamRetry(ctx, b, w, pending)
}

func (e *Executor) cleanupUpstreamPods(ctx context.Context, w *wf.Workflow, oldPods []ResumePod) error {
	if err := e.checkUpstreamPods(ctx, w, oldPods); err != nil {
		return err
	}
	if err := e.deleteResumePods(ctx, ResumePlan{Pods: oldPods}); err != nil {
		return pendingUpstream(err)
	}
	// Wait within this accepted call; never submit another native retry.
	client := e.config.Pods.(resumePodsClient)
	err := wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 5*time.Second, true, func(ctx context.Context) (bool, error) {
		pods, err := client.List(ctx, meta.ListOptions{LabelSelector: "workflows.argoproj.io/workflow=" + w.Name})
		if err != nil {
			return false, err
		}
		for _, p := range pods.Items {
			for _, old := range oldPods {
				if p.Name == old.Name {
					return false, nil
				}
			}
		}
		return true, nil
	})
	if err != nil {
		return pendingUpstream(err)
	}
	return nil
}

func (e *Executor) releaseUpstreamRetry(ctx context.Context, b nativebinding.RunBinding, w *wf.Workflow, pending upstreamRetry) error {
	r, err := e.config.Runs.Run(ctx, b.RunID)
	if err != nil {
		return err
	}
	if err = e.holdReleaseReadiness(ctx, b, model.LiveHold{HeldNotice: pending.Hold}); err != nil {
		return err
	}
	current, err := e.config.Workflows.Get(ctx, w.Name, meta.GetOptions{})
	if err != nil {
		return pendingUpstream(err)
	}
	if current.UID != w.UID || current.Spec.Shutdown != "" || current.Annotations[upstreamRetryAnnotation] != w.Annotations[upstreamRetryAnnotation] {
		return resumeRefusal("upstream retry changed", "native dispatch receipt changed")
	}
	if err = e.checkUpstreamPause(r, current); err != nil {
		return err
	}
	annotations := maps.Clone(current.Annotations)
	delete(annotations, upstreamRetryAnnotation)
	_, err = e.patchUpstream(ctx, current, []map[string]any{
		{"op": "test", "path": "/spec/suspend", "value": true},
		{"op": "add", "path": "/spec/suspend", "value": suspendWithout(annotations, r.Admission.Workflow.Spec.Suspend)},
		{"op": "add", "path": "/metadata/annotations", "value": annotations},
	})
	return e.upstreamRetryReply(ctx, w, err)
}

func (e *Executor) upstreamRetryReply(ctx context.Context, w *wf.Workflow, err error) error {
	if err == nil {
		return nil
	}
	// A lost acknowledgement is success only after the receipt and pause clear.
	latest, readErr := e.config.Workflows.Get(ctx, w.Name, meta.GetOptions{})
	if readErr == nil && latest.UID == w.UID && latest.Spec.Shutdown == "" && heldRunEnd(latest) == "" && latest.Annotations[upstreamRetryAnnotation] == "" && (latest.Spec.Suspend == nil || !*latest.Spec.Suspend || pausedOnlyByHold(latest)) {
		return nil
	}
	return pendingUpstream(err)
}

func decodeUpstreamRetry(raw string, q HoldResumeRequest) (upstreamRetry, error) {
	var pending upstreamRetry
	if len(raw) > 16<<10 || json.Unmarshal([]byte(raw), &pending) != nil {
		return pending, ownership(nil)
	}
	if q.Patch != "" {
		return pending, resumeRefusal("paused rerun cannot change patch", "finish the accepted rerun without a patch submission")
	}
	h := pending.Hold
	if pending.FromStep != q.FromStep || h.PodUID != q.Hold.PodUID || h.Generation != q.Hold.Generation || q.Hold.Step != "" && h.Step != q.Hold.Step {
		return pending, resumeRefusal("upstream retry request changed", "repeat from_step, pod_uid and hold_generation from the accepted request")
	}
	return pending, nil
}

func pendingUpstream(cause error) error {
	if apierrors.IsNotFound(cause) {
		cause = nil
	}
	return publicerr.New(publicerr.Unavailable, "upstream retry is paused", "Repeat run_resume with the same from_step, pod_uid and hold_generation to finish the accepted retry.", cause)
}

func (e *Executor) checkUpstreamPause(r stateport.Run, w *wf.Workflow) error {
	if terminalChild(r) || w.Status.Phase != wf.WorkflowRunning || w.Spec.Shutdown != "" || w.DeletionTimestamp != nil || w.Spec.Suspend == nil || !*w.Spec.Suspend {
		return resumeRefusal("upstream retry stopped", "native pause or run authority changed")
	}
	if w.Spec.ActiveDeadlineSeconds != nil && !w.Status.StartedAt.IsZero() && !e.config.Now().Before(w.Status.StartedAt.Add(time.Duration(*w.Spec.ActiveDeadlineSeconds)*time.Second)) {
		return resumeRefusal("native deadline elapsed", "cancel this run and push for a fresh run")
	}
	expected := w.DeepCopy()
	expected.Spec.Suspend = r.Admission.Workflow.Spec.Suspend
	return sameLiveSpec(r.Admission.Workflow, expected)
}

func (e *Executor) checkUpstreamPods(ctx context.Context, w *wf.Workflow, pods []ResumePod) error {
	for _, old := range pods {
		if old.UID == "" {
			continue
		}
		p, err := e.config.Pods.Get(ctx, old.Name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		if p.UID != old.UID || !controlledBy(w, p) {
			return ownership(nil)
		}
	}
	return nil
}
