package argojob

import (
	"context"
	"errors"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"k8s.io/apimachinery/pkg/fields"
)

// Plan the retry from native edges and the sealed YAML plan. Argo owns the reset
// set; Oberth only verifies that this set can safely consume assisted source.
type fromStepInput struct {
	plan      admissioncontract.Plan
	hold      model.LiveHold
	from      string
	templates []admissioncontract.TemplateSnapshot
}

func planFromStep(ctx context.Context, w *wf.Workflow, in fromStepInput) (*wf.Workflow, []string, error) {
	if err := checkFromPlan(in.plan, in.from); err != nil {
		return nil, nil, err
	}
	if w.Spec.Suspend != nil && *w.Spec.Suspend && !pausedOnlyByHold(w) {
		return nil, nil, resumeRefusal("upstream retry unavailable", "Workflow is suspended")
	}
	id, err := fromStepNode(w, in)
	if err != nil {
		return nil, nil, err
	}
	// Feed the held command's failure to Argo's pure planner. The live object
	// stays Running; only the fenced dispatch can change it.
	failed := w.DeepCopy()
	failed.Status.Phase = wf.WorkflowFailed
	n := failed.Status.Nodes[in.hold.NodeID]
	n.Phase = wf.NodeFailed
	failed.Status.Nodes[in.hold.NodeID] = n
	out, pods, err := formulateRetry(ctx, failed, fields.OneTermEqualSelector("id", id).String())
	if err != nil {
		return nil, nil, err
	}
	// This is the same live run: keep its deadlines and volume identities.
	out.Status.Phase = w.Status.Phase
	out.Status.StartedAt = w.Status.StartedAt
	out.Status.PersistentVolumeClaims = w.Status.PersistentVolumeClaims
	for key, n := range out.Status.Nodes {
		n.StartedAt = w.Status.Nodes[key].StartedAt
		out.Status.Nodes[key] = n
	}
	if err = checkFromRetryScope(w, out, in.templates); err != nil {
		return nil, nil, err
	}
	if err = checkFromOutputs(in.plan, w, out); err != nil {
		return nil, nil, err
	}
	if err = markUpstreamAttempts(w, out); err != nil {
		return nil, nil, err
	}
	return out, pods, nil
}

func checkFromPlan(plan admissioncontract.Plan, from string) error {
	if !plan.Exact {
		return resumeRefusal("upstream retry unavailable", "plan is unresolved")
	}
	entry := slices.IndexFunc(plan.Entries, func(e admissioncontract.PlanEntry) bool { return plan.StepSelector(e.Path) == from })
	if entry < 0 {
		return resumeRefusal("upstream step not found", "use a plan path from run_get")
	}
	target := plan.Entries[entry]
	if !target.HoldArmed || !target.HoldEligible {
		return resumeRefusal("upstream step not armed", target.UnarmedReason())
	}
	if routes := unsafeRetryRoutes(plan); len(routes) > 0 {
		e := publicerr.New(publicerr.InvalidTransition, reasonUnsafeRetryRoute, remedyStepOnlyResume, nil)
		e.Detail = "blocked by " + strings.Join(routes, ", ")
		return e
	}
	return nil
}

const (
	reasonUnsafeRetryRoute = "unsafe route after upstream retry"
	// The next call cannot carry the patch (a sensitive argument): say to resend it.
	remedyStepOnlyResume = "Use run_resume without from_step with the same patch only for sound inputs, otherwise push a fresh build."
)

// unsafeRetryRoutes names each plan step that forbids an upstream retry.
func unsafeRetryRoutes(plan admissioncontract.Plan) []string {
	var routes []string
	for _, e := range plan.Entries {
		kind := ""
		switch {
		case e.CredentialIntent:
			kind = "credential"
		case e.SecretRoute:
			kind = "secret"
		case e.Dynamic:
			kind = "unresolved"
		default:
			continue
		}
		if len(routes) == 3 {
			return append(routes, "more")
		}
		routes = append(routes, kind+" route "+plan.StepSelector(e.Path))
	}
	return routes
}

// stepOnlyResume offers the same hold's resume without from_step.
func stepOnlyResume(err error, q HoldResumeRequest) error {
	var e *publicerr.Error
	if !errors.As(err, &e) || e.Reason() != reasonUnsafeRetryRoute {
		return err
	}
	return e.WithNext(stepmodel.NextCall("run_resume", map[string]any{"id": q.Binding.RunID, "step": q.Hold.Step, "pod_uid": q.Hold.PodUID, "hold_generation": q.Hold.Generation}))
}

func fromStepNode(w *wf.Workflow, in fromStepInput) (string, error) {
	id := ""
	paths := indexPaths(w)
	retries := indexRetryPrefixes(w)
	for key, n := range w.Status.Nodes {
		if n.Type != wf.NodeTypePod {
			continue
		}
		if key != in.hold.NodeID && !n.Phase.Fulfilled(nil) {
			return "", resumeFinishing("Sibling step " + nodePath(w, n) + " has not ended")
		}
		if in.plan.StepSelector(paths[key].name) != in.from {
			continue
		}
		candidate := upstreamProducer(w, n, retries)
		if err := checkUpstreamPass(id, candidate); err != nil {
			return "", err
		}
		id = candidate.ID
	}
	if id == "" || id == in.hold.NodeID || !nativeReaches(w.Status.Nodes, id, in.hold.NodeID, map[string]bool{}) {
		return "", resumeRefusal("step is not upstream of the hold", "select a dependency of the held step")
	}
	return id, nil
}

func checkFromOutputs(plan admissioncontract.Plan, w, retry *wf.Workflow) error {
	removed, paths := map[string]bool{}, indexPaths(w)
	for key := range w.Status.Nodes {
		if _, kept := retry.Status.Nodes[key]; !kept {
			removed[paths[key].name] = true
		}
	}
	for _, e := range plan.Entries {
		if removed[e.Path] && (e.OutputParameters || e.ResultConsumed) {
			return resumeRefusal("upstream outputs cannot resume", "rerun would mix output parameters or outputs.result")
		}
	}
	return nil
}

func nativeReaches(nodes wf.Nodes, from, to string, seen map[string]bool) bool {
	if from == to {
		return true
	}
	if seen[from] {
		return false
	}
	seen[from] = true
	for _, child := range nodes[from].Children {
		if nativeReaches(nodes, child, to, seen) {
			return true
		}
	}
	return false
}

func (e *Executor) resumeFromStep(ctx context.Context, q HoldResumeRequest, w *wf.Workflow) error {
	r, err := e.config.Runs.Run(ctx, q.Binding.RunID)
	if err != nil {
		return err
	}
	if e.config.PatchStore == nil {
		return resumeRefusal("patch checkpoint unavailable", "a fresh Pod requires durable patch recovery")
	}
	if _, _, err = planFromStep(ctx, w, fromStepInput{r.Admission.Plan, q.Hold, q.FromStep, r.Admission.Templates}); err != nil {
		return stepOnlyResume(err, q)
	}
	id, err := q.BeforeResume(ctx)
	if err != nil {
		return err
	}
	if err = e.holdDispatchReady(ctx, q); err != nil {
		return err
	}
	if err = e.foldHeldPatch(ctx, q, w); err != nil {
		return err
	}
	if err = e.retainAssist(ctx, q, w); err != nil {
		return err
	}
	return e.dispatchFromStep(ctx, q, id)
}

func (e *Executor) dispatchFromStep(ctx context.Context, q HoldResumeRequest, id string) error {
	r, err := e.config.Runs.Run(ctx, q.Binding.RunID)
	if err != nil {
		return err
	}
	// Recheck the exact native attempt after capture and immediately before intent.
	w, err := e.actionableHold(ctx, q.Binding, &q.Hold, q.SecretPush)
	if err != nil {
		return holdActionError(err)
	}
	out, names, err := planFromStep(ctx, w, fromStepInput{r.Admission.Plan, q.Hold, q.FromStep, r.Admission.Templates})
	if err != nil {
		return err
	}
	pods, err := e.resumePodList(ctx, w.Name)
	if err != nil {
		return err
	}
	deleted, err := resumePods(names, pods, w.UID)
	if err != nil {
		return err
	}
	if err = bindUpstreamAttempts(out, id); err != nil {
		return err
	}
	pending := upstreamRetry{FromStep: q.FromStep, Operation: id, Hold: q.Hold.HeldNotice, Pods: deleted}
	changes, err := upstreamRetryChanges(ctx, w, out, pending)
	if err != nil {
		return err
	}
	if err = q.BeforeDispatch(ctx); err != nil {
		return err
	}
	if err = e.retainUpstreamEvidence(ctx, Projection{RunID: q.Binding.RunID, Plan: r.Admission.Plan, Workflow: w, Pods: pods}); err != nil {
		return err
	}
	staged, err := e.patchUpstream(ctx, w, changes)
	if err != nil {
		return err
	}
	return e.finishUpstreamRetry(ctx, q.Binding, staged, pending)
}

func upstreamCycle(q HoldResumeRequest, h model.HeldNotice) stateport.HoldAction {
	return stateport.HoldAction{RunID: q.Binding.RunID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: q.Binding.Workflow.UID, Generation: h.Generation}}
}

func upstreamProducer(w *wf.Workflow, n wf.NodeStatus, retries map[string]retryPrefix) wf.NodeStatus {
	if parent, ok := retries[n.Name]; ok {
		return w.Status.Nodes[parent.nodeID]
	}
	return n
}

func checkUpstreamPass(previous string, n wf.NodeStatus) error {
	if previous != "" && previous != n.ID || n.Phase != wf.NodeSucceeded {
		return resumeRefusal("upstream step is not a single pass", "use an unambiguous passed plan step")
	}
	return nil
}
