package argojob

import (
	"context"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/workflow/packer"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"
)

// Observation carries native facts; terminal recording belongs to the service.
type Observation struct {
	Steps          []stepmodel.RunStep
	Nodes          []stateport.Node
	Status         stepmodel.RunStatus
	Phase          stepmodel.NativePhase
	Reason, Detail string
	Failure        *stepmodel.FailureRecord
	Diagnostic     *stepmodel.NativeDiagnostic
	Complete       bool
	workflow       *wf.Workflow
}
type projected struct {
	step stepmodel.RunStep
}

// Project reads copies and folds retry nodes into the admitted logical paths.
type Projection struct {
	VolumePodsUnknown           bool
	VolumeNodePods              []*core.Pod // Peers on or potentially binding to a volume node.
	WorkspaceVolumes            map[string]*core.PersistentVolume
	CancellationAccepted        bool
	DeliveryEvidenceUnavailable bool
	RunID                       string
	Infrastructure              []runlog.InfrastructureReceipt
	Plan                        admissioncontract.Plan
	Workflow                    *wf.Workflow
	Pods                        []*core.Pod
	Events                      []core.Event
	Nodes                       []*core.Node
	Previous                    []stepmodel.RunStep
	PreviousNodes               []stateport.Node
}

func Project(ctx context.Context, in Projection) (Observation, error) {
	if err := ctx.Err(); err != nil {
		return Observation{}, err
	}
	plan, w, pods, prev := in.Plan, in.Workflow.DeepCopy(), in.Pods, in.Previous
	if err := packer.DecompressWorkflow(ctx, w); err != nil {
		return Observation{}, err
	}
	out := Observation{workflow: w, Phase: stepmodel.NativePhase(w.Status.Phase), Detail: runDetail(w), Complete: len(w.Status.Nodes) > 0 && w.Status.OffloadNodeStatusVersion == ""}
	if !out.Phase.Valid() {
		out.Phase = stepmodel.NativeUnknown
	}
	groups, paths, err := groupNativeNodes(ctx, w)
	if err != nil {
		return Observation{}, err
	}
	attempts, err := upstreamAttempts(w)
	if err != nil {
		return Observation{}, err
	}
	armed := armedPlan(plan)
	rows := []projected{}
	waits := waitingLocks(w, paths)
	for _, entry := range plan.Entries {
		if err := ctx.Err(); err != nil {
			return Observation{}, err
		}
		var outcome string
		if plan.Notify.Step != "" && plan.StepSelector(entry.Path) == plan.Notify.Step {
			outcome = plan.Notify.Parameter
		}
		rows = appendPlan(rows, projectionInput{outcome: outcome, assistArmed: armed, runID: in.RunID, infrastructure: in.Infrastructure, deliveryEvidenceUnavailable: in.DeliveryEvidenceUnavailable, entry: entry, attempts: attempts, w: w, pods: pods, nodes: in.Nodes, workspaceVolumes: in.WorkspaceVolumes, volumeNodePods: in.VolumeNodePods, volumePodsUnknown: in.VolumePodsUnknown, groups: groups, out: &out, paths: paths, waits: waits, previous: prev, previousNodes: in.PreviousNodes})
	}
	seen := 0
	for _, nodes := range groups {
		seen += len(nodes)
	}
	if len(out.Nodes) != seen {
		out.Complete = false
	}
	projectUpstreamAttempts(&out, in.PreviousNodes, attempts)
	mergeEvidence(&out, in.PreviousNodes)
	refreshPodContinuity(out.Nodes, projectionInput{assistArmed: armed, runID: in.RunID, infrastructure: in.Infrastructure, deliveryEvidenceUnavailable: in.DeliveryEvidenceUnavailable, w: w, pods: pods, paths: paths})
	rows = mergeRows(rows, prev, plan, out.Nodes)
	holds := projectionInput{w: w, pods: pods, previous: prev, previousNodes: in.PreviousNodes}
	for i := range rows {
		keepHeldCommandExit(&rows[i].step, holds)
		alignStepReason(&rows[i].step)
		out.Steps = append(out.Steps, rows[i].step)
	}
	out.Steps = stateport.PlanSteps(plan, out.Steps)
	boundReports(out.Steps)
	finishProjection(&out, w, rows, in.CancellationAccepted)
	out.Diagnostic = observationDiagnostic(out, w)
	captureFailureEvidence(&out, in)
	return out, nil
}

type projectionInput struct {
	outcome                     string
	volumePodsUnknown           bool
	volumeNodePods              []*core.Pod
	workspaceVolumes            map[string]*core.PersistentVolume
	attempts                    map[string]upstreamAttempt
	assistArmed                 bool
	deliveryEvidenceUnavailable bool
	runID                       string
	infrastructure              []runlog.InfrastructureReceipt
	entry                       admissioncontract.PlanEntry
	w                           *wf.Workflow
	pods                        []*core.Pod
	nodes                       []*core.Node
	groups                      map[string][]wf.NodeStatus
	out                         *Observation
	paths                       nativePaths
	waits                       map[string]string
	previous                    []stepmodel.RunStep
	previousNodes               []stateport.Node
}

func appendPlan(rows []projected, in projectionInput) []projected {
	paths := plannedPaths(in)
	for _, path := range paths {
		waiting := waitingFor(in.w, in.waits, path)
		row := projected{step: stepmodel.RunStep{Path: path, Name: in.entry.Name, Status: stepmodel.StepPending, DisplayReason: waiting}}
		row.step.Diagnostic = workflowDiagnostic(waiting, "", in.w)
		if waiting != reasonWaiting && !terminalWorkflow(in.w) {
			row.step.Detail = waitingDetail(in.w, waiting)
		}
		nodes := in.groups[path]
		sort.Slice(nodes, func(i, j int) bool { return in.paths.less(nodes[i], nodes[j]) })
		for _, n := range nodes {
			projectAttempt(&row, in, n)
		}
		row.step.AttemptCount = len(nodes)
		if len(nodes) == 0 && terminalWorkflow(in.w) {
			row.step.Status, row.step.DisplayReason = unobservedStep(path, in.previous)
			in.out.Complete = false
		}
		rows = append(rows, row)
	}
	if in.entry.Dynamic && len(paths) == 0 {
		status, reason := stepmodel.StepPending, waitingFor(in.w, in.waits, in.entry.Path)
		if terminalWorkflow(in.w) {
			status, reason = stepmodel.StepSkipped, reasonNotReached
		}
		rows = append(rows, projected{step: stepmodel.RunStep{Path: in.entry.Path, Name: in.entry.Name, Status: status, DisplayReason: reason}})
		in.out.Complete = false
	}
	return rows
}
func plannedPaths(in projectionInput) []string {
	if !in.entry.Dynamic {
		return []string{in.entry.Path}
	}
	known := map[string]bool{}
	for path := range in.groups {
		if underPath(path, in.entry.Path) {
			known[path] = true
		}
	}
	for _, s := range in.previous {
		if s.Path != in.entry.Path && underPath(s.Path, in.entry.Path) {
			known[s.Path] = true
		}
	}
	return slices.Sorted(maps.Keys(known))
}
func projectAttempt(row *projected, in projectionInput, n wf.NodeStatus) {
	row.step.Report = stepReport(in.entry.ReportParameter, n)
	row.step.ScheduleOutcome = scheduleOutcome(in.outcome, n)
	a := projectedAttempt(in, n)
	attempt := a.Attempt
	p := boundPod(in.w, n, in.pods)
	d := diagnose(n, p, stoppedNode(in, n), nodeTemplate(in.w, n, admissioncontract.MaxNestingDepth))
	d = receiptDiagnosis(d, in, n, p)
	d = pressureDiagnosis(d, n, p, in.nodes)
	d = resourceDiagnosis(d, p)
	d = workspaceVolumeDiagnosis(d, in, p)
	d = retainedPendingScheduling(d, in, n, p)
	d = schedulingDeadlineDiagnosis(d, in, n, p)
	d = heldCommandDiagnosis(d, in, n, p)
	if p == nil && (stoppedLockWait(in, n) || retiredLockWait(n) && heldRunEnd(in.w) != "") {
		n.Phase, n.Type = wf.NodeSkipped, wf.NodeTypeSkipped
		d = diagnosis{reason: reasonNotReached}
	}
	row.step.Status, row.step.DisplayReason, row.step.Detail, row.step.FailureClass = volumeStepStatus(n.Phase, d), d.reason, d.detail, d.class
	if lock := waitingLock(n); lock != "" {
		row.step.DisplayReason = lockReason(lock)
		row.step.Detail = strings.TrimSpace(row.step.Detail + "\n" + detailLockStatus)
	}
	row.step.Diagnostic = projectedDiagnostic(in, p, d, row.step.DisplayReason)
	if row.step.StartedAt == nil {
		row.step.StartedAt = timePointer(n.StartedAt.Time)
	}
	row.step.FinishedAt = timePointer(n.FinishedAt.Time)
	podName, podUID := "", ""
	if p != nil {
		podName, podUID = p.Name, string(p.UID)
		row.step.Logs = append(row.step.Logs, stepmodel.LogSelector{NodeID: n.ID, PodName: p.Name, Container: d.container})
	}
	row.step.Attempts = append(row.step.Attempts, stepmodel.StepAttempt{NodeID: n.ID, PodName: podName, Status: row.step.Status, Attempt: attempt})
	in.out.Nodes = append(in.out.Nodes, stateport.Node{RestartCycle: a.Cycle, PodUID: podUID, NodeID: n.ID, Order: append([]int(nil), in.paths[n.ID].order...), Path: row.step.Path, Template: n.TemplateName, Boundary: n.BoundaryID, PodName: podName, Message: d.detail, Attempt: attempt, Status: row.step.Status, NeverRunSkip: neverRunSkip(n, in.pods), PodRestarted: n.FailedPodRestarts > 0, Exit: d.exit, Credential: new(in.entry.CredentialIntent), StartedAt: timePointer(n.StartedAt.Time), FinishedAt: timePointer(n.FinishedAt.Time)})
	if !terminalStep(row.step.Status) || d.exit == nil && n.Phase != wf.NodeSkipped && n.Phase != wf.NodeOmitted {
		in.out.Complete = false
	}
}

// runDetail is the native message; a run still pending on a workflow-level
// lock also points to lock status, as a step waiting for a lock does.
func runDetail(w *wf.Workflow) string {
	s := w.Status.Synchronization
	pending := w.Status.Phase == "" || w.Status.Phase == wf.WorkflowPending
	if !pending || s == nil || (s.Semaphore == nil || len(s.Semaphore.Waiting) == 0) && (s.Mutex == nil || len(s.Mutex.Waiting) == 0) {
		return w.Status.Message
	}
	return strings.TrimSpace(w.Status.Message + "\n" + detailLockStatus)
}

func nodeStatus(p wf.NodePhase) stepmodel.StepStatus {
	switch p {
	case wf.NodePending:
		return stepmodel.StepQueued
	case wf.NodeRunning:
		return stepmodel.StepRunning
	case wf.NodeSucceeded:
		return stepmodel.StepPassed
	case wf.NodeFailed, wf.NodeError:
		return stepmodel.StepFailed
	case wf.NodeSkipped, wf.NodeOmitted:
		return stepmodel.StepSkipped
	default:
		return stepmodel.StepUnknown
	}
}
func executable(n wf.NodeStatus) bool {
	return n.Type == wf.NodeTypePod || n.Type == wf.NodeTypeSuspend || n.Type == wf.NodeTypeSkipped || n.Type == wf.NodeTypeHTTP || n.Type == wf.NodeTypePlugin
}
func timePointer(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
func terminalWorkflow(w *wf.Workflow) bool {
	return w.Status.Phase == wf.WorkflowSucceeded || w.Status.Phase == wf.WorkflowFailed || w.Status.Phase == wf.WorkflowError
}
func underPath(path, base string) bool {
	return base == "" || path == base || strings.HasPrefix(path, base+".") || strings.HasPrefix(path, base+"(") || strings.HasPrefix(path, base+"[")
}

// finishProjection gives an unfinished Workflow its status by the run-status
// rule and a finished one its verdict.
func finishProjection(out *Observation, w *wf.Workflow, rows []projected, cancellationAccepted bool) {
	out.Failure = primaryFailure(rows)
	if finishVolumeRefusal(out) {
		return
	}
	if !terminalWorkflow(w) {
		waiting := queuedReason(rows)
		if quotaRefusal(w.Status.Message) && w.Status.Phase == wf.WorkflowPending {
			waiting = reasonQuotaWait
		}
		out.Status, out.Reason = stepmodel.Progress(stepmodel.RunQueued, "", out.Steps, waiting)
		return
	}
	out.Status, out.Reason = runVerdict(w, out.Steps, cancellationAccepted)
	if quotaRefusal(w.Status.Message) && out.Status == stepmodel.RunFailed && out.Failure == nil {
		out.Reason = reasonQuota
	}
	if out.Status == stepmodel.RunPassed || out.Status == stepmodel.RunCancelled {
		out.Failure = nil
	}
	if end := heldRunEnd(w); end == "" || out.Reason != end {
		finishFailureReason(out, rows)
	}
}
func groupNativeNodes(ctx context.Context, w *wf.Workflow) (map[string][]wf.NodeStatus, nativePaths, error) {
	paths := indexPaths(w)
	groups := make(map[string][]wf.NodeStatus)
	for _, n := range w.Status.Nodes {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if executable(n) {
			path := paths[n.ID].name
			groups[path] = append(groups[path], n)
		}
	}
	return groups, paths, nil
}
func unobservedStep(path string, previous []stepmodel.RunStep) (stepmodel.StepStatus, string) {
	for _, s := range previous {
		if s.Path == path && s.AttemptCount > 0 {
			return stepmodel.StepUnknown, reasonUnknown
		}
	}
	return stepmodel.StepSkipped, reasonNotReached
}

func finishFailureReason(out *Observation, rows []projected) {
	if out.Status == stepmodel.RunFailed && out.Failure != nil {
		for _, r := range rows {
			if r.step.Path == out.Failure.Step {
				out.Reason = r.step.DisplayReason
			}
		}
	}
}

func projectedAttempt(in projectionInput, n wf.NodeStatus) upstreamAttempt {
	a := nativeAttempt(n, in.paths, in.attempts)

	if _, marked := in.attempts[n.ID]; !marked && a.Cycle == 0 {
		for _, old := range in.previousNodes {
			if old.NodeID == n.ID && old.RestartCycle == 0 {
				a.Attempt = old.Attempt
			}
		}
	}
	return a
}

func refusedVolumeStep(s stepmodel.RunStep) bool {
	return s.Status == stepmodel.StepFailed && s.FailureClass == stepmodel.FailureInfrastructure && s.Diagnostic != nil && len(s.Diagnostic.BoundVolumes) > 0
}
