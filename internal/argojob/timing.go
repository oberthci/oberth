package argojob

import (
	"context"
	"crypto/rand"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	"slices"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// TimingStore is independent of native evidence generations and control writes.
type TimingStore interface {
	TypicalCPU(context.Context, int64, []string) (map[string]float64, error)
	SaveNativeTiming(context.Context, stateport.NativeTimingBatch) error
	SaveNativeTimings(context.Context, []stateport.NativeTimingBatch) error
	WorkflowTiming(context.Context, string) (stepmodel.NativeTiming, error)
	NativeTimingPaths(context.Context, string) ([]string, error)
	NativeTiming(context.Context, string, []string) (map[string]stepmodel.NativeTiming, error)
}

type timingRegistry struct {
	mu      sync.Mutex
	process string
	owners  map[string]*timingOwner
	nodes   map[string]map[*timingOwner]struct{}
}

type timingOwner struct {
	binding                       nativebinding.RunBinding
	plan                          admissioncontract.Plan
	owner                         *Executor
	workflow                      stepmodel.NativeTiming
	steps                         map[string]stepmodel.NativeTiming
	nodes                         map[string]*timingNodeLink
	details                       map[string]stateport.NativeDetail
	dirtyDetails                  map[string]bool
	dictionaryBytes               int
	pendingPods                   map[string]pendingPodTiming
	dirty                         map[string]bool
	changed, loaded, sealed       bool
	finished                      bool
	receiptOnly                   bool
	until                         time.Time
	lastFlush                     time.Time
	workflowFingerprint           [32]byte
	workflowSeen, workflowDeleted bool
}

func newTimings() *timingRegistry {
	return &timingRegistry{process: rand.Text(), owners: map[string]*timingOwner{}, nodes: map[string]map[*timingOwner]struct{}{}}
}

func (r *timingRegistry) attach(e *Executor, b nativebinding.RunBinding, plan admissioncontract.Plan) {
	if e.config.Timing == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if old := r.owners[b.Workflow.Name]; old != nil && old.binding == b {
		old.owner = e
		old.receiptOnly = false
		return
	}
	if old := r.owners[b.Workflow.Name]; old != nil {
		r.removeNodeOwner(old)
	}
	t := &timingOwner{binding: b, plan: plan, owner: e, workflow: stepmodel.NativeTiming{WorkflowUID: b.Workflow.UID, Process: r.process, Incomplete: true}, steps: map[string]stepmodel.NativeTiming{}, details: map[string]stateport.NativeDetail{}, dirtyDetails: map[string]bool{}, dirty: map[string]bool{}}
	r.owners[b.Workflow.Name] = t
}

func (r *timingRegistry) receive(event argowatch.NativeObservation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if event.Object == nil {
		r.receiveHealth(event)
		return
	}
	r.receiveObject(event)
}

func (e *Executor) flushTiming(ctx context.Context, t *tracking, fence bool) error {
	if e.config.Timing == nil {
		return nil
	}
	if err := e.loadTiming(ctx, t); err != nil {
		return err
	}
	r := e.timings
	r.mu.Lock()
	owner := r.owners[t.binding.Workflow.Name]
	if owner == nil || owner.owner != e || !owner.changed {
		r.mu.Unlock()
		return nil
	}
	if delay := owner.flushDelay(e.config.Now()); !fence && delay > 0 {
		e.queue.AddAfter(timingQueueKey(t.binding.Workflow.Name), delay)
		r.mu.Unlock()
		return nil
	}
	owners := e.dueTimings(owner, fence)
	batches := make([]stateport.NativeTimingBatch, len(owners))
	for i, peer := range owners {
		batches[i] = peer.batch()
		peer.lastFlush = e.config.Now()
	}
	r.mu.Unlock()
	return e.saveTimings(ctx, owners, batches)
}

func (t *timingOwner) batch() stateport.NativeTimingBatch {
	b := stateport.NativeTimingBatch{RunID: t.binding.RunID, Workflow: t.workflow.Clone(), Steps: map[string]stepmodel.NativeTiming{}}
	b.Workflow.Incomplete = !t.workflowObserved()
	for key, step := range t.steps {
		incomplete := !stepTimingObserved(step)
		b.Workflow.Incomplete = b.Workflow.Incomplete || incomplete
		if t.dirty[key] {
			step.Incomplete = incomplete
			b.Steps[key] = step.Clone()
		}
	}
	for digest := range t.dirtyDetails {
		b.Details = append(b.Details, t.details[digest])
	}
	return b
}

// observed says that the end of every attempt and of the run is known. Later
// deletions and watch breaks, such as Pod collection, take nothing from it.
func (t *timingOwner) observed() bool {
	if !t.workflowObserved() {
		return false
	}
	for _, step := range t.steps {
		if !stepTimingObserved(step) {
			return false
		}
	}
	return true
}

func (t *timingOwner) workflowObserved() bool {
	return t.finished && len(t.steps) > 0 && len(t.pendingPods) == 0 && timingObserved(t.workflow)
}

func stepTimingObserved(step stepmodel.NativeTiming) bool {
	return timingObserved(step) && !slices.ContainsFunc(step.Attempts, unfinishedTimingAttempt)
}

func timingObserved(value stepmodel.NativeTiming) bool {
	return value.Cutoff != nil && len(value.Sources) > 0 &&
		len(value.Gaps) == 0 && value.Omitted == (stepmodel.NativeOmissions{}) &&
		!slices.ContainsFunc(value.Sources, func(c stepmodel.NativeCoverage) bool { return c.Unknown })
}

func unfinishedTimingAttempt(a stepmodel.NativeAttemptTiming) bool {
	return a.ControllerFinished == nil || slices.ContainsFunc(a.Containers, func(c stepmodel.NativeContainerTiming) bool {
		return c.Started == nil || c.Finished == nil
	})
}

func (e *Executor) timingDeadline(t *tracking) {
	if e.config.Timing == nil {
		return
	}
	e.timings.mu.Lock()
	defer e.timings.mu.Unlock()
	if owner := e.timings.owners[t.binding.Workflow.Name]; owner != nil {
		owner.until = t.evidenceUntil
	}
}

func (e *Executor) loadTiming(ctx context.Context, t *tracking) error {
	r := e.timings
	r.mu.Lock()
	owner := r.owners[t.binding.Workflow.Name]
	if owner == nil || owner.loaded {
		r.mu.Unlock()
		return nil
	}
	r.mu.Unlock()
	old, err := e.config.Timing.WorkflowTiming(ctx, t.binding.RunID)
	if err != nil {
		return err
	}
	paths, err := e.config.Timing.NativeTimingPaths(ctx, t.binding.RunID)
	if err != nil {
		return err
	}
	steps, err := e.config.Timing.NativeTiming(ctx, t.binding.RunID, paths)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if owner.loaded {
		return nil
	}
	owner.loaded = true
	owner.restore(old, steps)
	return nil
}

func (r *timingRegistry) receiveHealth(event argowatch.NativeObservation) {
	for _, t := range r.owners {
		if !t.accepts() || event.Source == "node" && !t.hasNodeTiming() || t.observed() {
			continue
		}
		sequence := t.workflow.Sequence
		t.health(event)
		if t.workflow.Sequence != sequence {
			t.owner.queue.Add(timingQueueKey(t.binding.Workflow.Name))
		}
	}

}

func (r *timingRegistry) receiveObject(event argowatch.NativeObservation) {
	if node, ok := event.Object.(*core.Node); ok {
		r.receiveNode(event, node)
		return
	}
	name := ""
	switch object := event.Object.(type) {
	case *wf.Workflow:
		name = object.Name
	case *core.Pod:
		name = object.Labels["workflows.argoproj.io/workflow"]
	}
	if t := r.owners[name]; t != nil && t.accepts() && t.object(event) {
		t.owner.queue.Add(timingQueueKey(name))
	}
}
