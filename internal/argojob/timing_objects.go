package argojob

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func (t *timingOwner) object(event argowatch.NativeObservation) bool {
	if staleTimingObject(t.workflow, event) || event.Deleted && t.observed() {
		return false
	}
	sequence := t.workflow.Sequence
	switch object := event.Object.(type) {
	case *wf.Workflow:
		if string(object.UID) != t.binding.Workflow.UID || object.Name != t.binding.Workflow.Name || object.Namespace != t.binding.Workflow.Namespace {
			return false
		}
		defer t.advanceTimingInput(event)
		if t.sameWorkflowInput(object, event) {
			return false
		}
		t.workflowObject(event, object)
		return t.workflow.Sequence != sequence
	case *core.Pod:
		w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: t.binding.Workflow.Name, Namespace: t.binding.Workflow.Namespace, UID: types.UID(t.binding.Workflow.UID)}}
		if !controlledBy(w, object) || object.Namespace != w.Namespace {
			return false
		}
		defer t.advanceTimingInput(event)
		t.podObject(event, object)
		return t.workflow.Sequence != sequence
	}
	return false
}

func (t *timingOwner) workflowObject(event argowatch.NativeObservation, w *wf.Workflow) {
	paths := indexPaths(w)
	t.missedSteps(event, w)
	t.observeWorkflowNodes(event, w, paths)
	finished := !t.finished && terminalWorkflow(w) && event.Healthy && event.Synced
	t.finished = t.finished || finished
	before := t.workflow.Clone()
	if w.Status.Phase == wf.WorkflowPending && len(t.workflow.Attempts) == 0 {
		t.workflow.Attempts = []stepmodel.NativeAttemptTiming{{QueuedObserved: new(event.At), QueuedSource: "native_pending_observed"}}
	}
	t.cause(&t.workflow, event, timingCause{cause: nativeCause(waitingFor(w, waitingLocks(w, paths), "")), message: w.Status.Message})
	if finished || !reflect.DeepEqual(before, t.workflow) || event.Deleted || needsTimingReobservation(t.workflow, event) {
		t.touchWorkflow(event)
	}
}

// missedSteps records work already running or finished at the first workflow observation.
func (t *timingOwner) missedSteps(event argowatch.NativeObservation, w *wf.Workflow) {
	if event.Sequence != 0 && !trustedTimingSource(t.workflow, event.Source) && startedPodNode(w) {
		t.workflow.Gaps = append(t.workflow.Gaps, stepmodel.NativeObservationGap{Source: event.Source, Until: new(event.At)})
	}
}

// A source that only reported its health has not delivered this run yet.
func trustedTimingSource(value stepmodel.NativeTiming, source string) bool {
	return slices.ContainsFunc(value.Sources, func(c stepmodel.NativeCoverage) bool { return c.Source == source && c.LastTrusted != nil })
}

func startedPodNode(w *wf.Workflow) bool {
	for _, node := range w.Status.Nodes {
		if node.Type == wf.NodeTypePod && (node.Phase == wf.NodeRunning || node.Fulfilled()) {
			return true
		}
	}
	return false
}

func (t *timingOwner) observeWorkflowNodes(event argowatch.NativeObservation, w *wf.Workflow, paths nativePaths) {
	for _, id := range slices.Sorted(maps.Keys(w.Status.Nodes)) {
		node := w.Status.Nodes[id]
		path := paths[id].name
		if !executable(node) || !t.admittedPath(path) {
			continue
		}
		t.workflowNode(event, w, node, path)
	}
}

func (t *timingOwner) admittedPath(path string) bool {
	for _, entry := range t.plan.Entries {
		if path == entry.Path || entry.Dynamic && underPath(path, entry.Path) {
			return true
		}
	}
	return false
}

func (t *timingOwner) row(path string) (stepmodel.NativeTiming, bool) {
	if value, ok := t.steps[path]; ok {
		return value.Clone(), true
	}
	if len(path) > 512 || len(t.steps)+len(t.pendingPods) >= stateport.NativeTimingKeys {
		t.workflow.Omitted.Keys++
		t.workflow.Sequence++
		t.changed = true
		return stepmodel.NativeTiming{}, false
	}
	return stepmodel.NativeTiming{WorkflowUID: t.binding.Workflow.UID, Process: t.workflow.Process, Incomplete: true}, true
}

func (t *timingOwner) commitRow(path string, before, value stepmodel.NativeTiming, event argowatch.NativeObservation) {
	if reflect.DeepEqual(before, value) && !event.Deleted && !needsTimingReobservation(value, event) {
		return
	}
	t.touchWorkflow(event)
	if event.Sequence != 0 {
		value = timingHealth(value, event, true)
	}
	value.Sequence, value.Cutoff = t.workflow.Sequence, new(event.At)
	t.setRow(path, stateport.BoundNativeTiming(value, path))
	t.dirty[path] = true
}

func needsTimingReobservation(value stepmodel.NativeTiming, event argowatch.NativeObservation) bool {
	if event.Sequence == 0 {
		return false
	}
	for _, source := range value.Sources {
		if source.Source == event.Source {
			return event.Epoch > source.Epoch || event.Healthy && !source.Healthy
		}
	}
	return true
}

func (t *timingOwner) touchWorkflow(event argowatch.NativeObservation) {
	if event.Sequence != 0 {
		t.workflow = timingHealth(t.workflow, event, true)
	}
	t.workflow.Sequence++
	t.workflow.Cutoff = new(event.At)
	t.workflow = stateport.BoundNativeTiming(t.workflow, "")
	t.changed = true
}

type timingCause struct {
	cause, pod, message, node, container string
	restart                              int32
}

func (t *timingOwner) cause(value *stepmodel.NativeTiming, event argowatch.NativeObservation, diagnosis timingCause) {
	if event.Sequence == 0 {
		return
	}
	cause, pod, message := diagnosis.cause, diagnosis.pod, diagnosis.message
	digest := ""
	if message != "" {
		digest = t.detail(value, message)
	}
	for i := len(value.Causes) - 1; i >= 0; i-- {
		old := &value.Causes[i]
		if old.Source == event.Source {
			if sameTimingCause(*old, diagnosis, event.Epoch) {
				if old.Open || !event.Healthy {
					observeTimingCause(old, digest, event.At)
					addTimingDetail(old, digest, value)
					return
				}
			}
			old.Open = false
			break
		}
	}
	if cause != "" {
		value.Causes = append(value.Causes, stepmodel.NativeCauseInterval{NodeID: diagnosis.node, Container: diagnosis.container, Restart: diagnosis.restart, Cause: cause, Source: event.Source, PodUID: pod, Epoch: event.Epoch, First: event.At, Last: event.At, Open: event.Healthy && !event.Deleted})
		addTimingDetail(&value.Causes[len(value.Causes)-1], digest, value)
	}
}

func observeTimingCause(interval *stepmodel.NativeCauseInterval, digest string, at time.Time) {
	if !interval.Open || digest == "" || slices.Contains(interval.Details, digest) {
		return
	}
	if at.Before(interval.Last) {
		interval.Inconsistent = true
		return
	}
	interval.Last = at
}

func sameTimingCause(old stepmodel.NativeCauseInterval, next timingCause, epoch uint64) bool {
	return old.Cause == next.cause && old.PodUID == next.pod && old.Epoch == epoch && old.NodeID == next.node && old.Container == next.container && old.Restart == next.restart
}

func addTimingDetail(interval *stepmodel.NativeCauseInterval, digest string, value *stepmodel.NativeTiming) {
	if digest == "" || slices.Contains(interval.Details, digest) {
		return
	}
	interval.Details = append(interval.Details, digest)
	if len(interval.Details) > 2 {
		interval.Details = []string{interval.Details[0], digest}
		value.Omitted.Details++
	}
}

func (t *timingOwner) detail(value *stepmodel.NativeTiming, message string) string {
	detail := stateport.BoundNativeDetail(message)
	if _, exists := t.details[detail.Digest]; exists {
		return detail.Digest
	}
	body, err := json.Marshal(detail)
	if err != nil || t.dictionaryBytes+len(body)+len(detail.Digest) > stateport.NativeDictionaryBytes {
		value.Omitted.Details++
		return ""
	}
	t.details[detail.Digest] = detail
	t.dirtyDetails[detail.Digest] = true
	t.workflow.Sequence++
	t.dictionaryBytes += len(body) + len(detail.Digest)
	t.changed = true
	return detail.Digest
}

func (t *timingOwner) workflowNode(event argowatch.NativeObservation, w *wf.Workflow, node wf.NodeStatus, path string) {
	pending := t.takePendingPods(node.ID, node.Name)
	value, ok := t.row(path)
	if !ok {
		return
	}
	before := value.Clone()
	index := slices.IndexFunc(value.Attempts, func(a stepmodel.NativeAttemptTiming) bool { return a.NodeID == node.ID })
	if index < 0 {
		value.Attempts = append(value.Attempts, stepmodel.NativeAttemptTiming{NodeID: node.ID, NodeName: node.Name})
		index = len(value.Attempts) - 1
	}
	a := &value.Attempts[index]
	a.ControllerStarted = retainedTimingEndpoint(a.ControllerStarted, timePointer(node.StartedAt.Time))
	a.ControllerFinished = retainedTimingEndpoint(a.ControllerFinished, timePointer(node.FinishedAt.Time))
	a.Inconsistent = a.Inconsistent || reversedTiming(a.ControllerStarted, a.ControllerFinished)
	if node.Phase == wf.NodePending && a.QueuedObserved == nil {
		a.QueuedObserved, a.QueuedSource = new(event.At), "native_pending_observed"
	}
	if template := nodeTemplate(w, node, admissioncontract.MaxNestingDepth); template != nil && node.Type == wf.NodeTypePod && len(a.Containers) == 0 {
		for _, name := range template.GetMainContainerNames() {
			a.Containers = append(a.Containers, stepmodel.NativeContainerTiming{Name: name})
		}
	}
	value = bindPendingPods(value, index, pending)
	receipt := wrapperCPUResult(w, node)
	for i := range value.Attempts {
		if value.Attempts[i].NodeID == node.ID {
			recordCPUUsage(receipt, &value.Attempts[i])
		}
	}
	d := diagnose(node, nil, false, nodeTemplate(w, node, admissioncontract.MaxNestingDepth))
	t.cause(&value, event, timingCause{node: node.ID, cause: nativeCause(d.reason), message: node.Message})
	t.commitRow(path, before, value, event)
}

func staleTimingObject(value stepmodel.NativeTiming, event argowatch.NativeObservation) bool {
	if event.Sequence == 0 {
		return false
	}
	for _, source := range value.Sources {
		if source.Source == event.Source {
			return event.Epoch < source.Epoch || event.Sequence <= source.Sequence
		}
	}
	return false
}
