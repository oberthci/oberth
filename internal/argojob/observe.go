package argojob

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Runs is the durable owner's binding and recovery surface.
type Runs interface {
	HoldRelease(context.Context, stateport.HoldAction) (string, error)
	HoldEndRecorded(context.Context, stateport.HoldEndQuery) (bool, error)
	AssistBanner(context.Context, stateport.HoldAction) (model.AssistCycle, string, error)
	OpenAssistCycle(context.Context, string, string) (model.AssistCycle, error)
	AssistPatchHead(context.Context, string) (model.AssistCycle, error)
	Assist(context.Context, stateport.Action, stateport.HoldAction) error
	AssistCycle(context.Context, stateport.HoldAction) (model.AssistCycle, error)
	Run(context.Context, string) (stateport.Run, error)
	Runs(context.Context, stateport.RunFilter) ([]stateport.Run, error)
	Steps(context.Context, string) ([]stepmodel.RunStep, error)
	BindWorkflow(context.Context, stateport.Action, nativebinding.RunBinding) error
	Obligations(context.Context, string) ([]stateport.Obligation, error)
}

// ProgressStore retains the native projection and raw evidence without control revisions.
type ProgressStore interface {
	SaveProgress(context.Context, string, stateport.Progress) error
	AdvanceNative(context.Context, string) error
	Nodes(context.Context, string) ([]stateport.Node, error)
	BeginEvidence(context.Context, stateport.Action, stateport.EvidenceStart) (int64, error)
	PutNodes(context.Context, stateport.Action, stateport.NodeBatch) error
	CompleteEvidence(context.Context, stateport.Action, stateport.EvidenceCompletion) error
}

// Reporter commits the terminal fact and best-effort informational hold notices.
type Reporter interface {
	Finished(context.Context, string, Observation) error
	Held(context.Context, model.HeldNotice) error
	HoldResult(context.Context, model.LiveHold) error
}

const observationAttempts = 5

type tracking struct {
	child                    *childObservation
	binding                  nativebinding.RunBinding
	plan                     admissioncontract.Plan
	previous                 []stepmodel.RunStep
	previousNodes            []stateport.Node
	waiting                  string
	diagnostic               *stepmodel.NativeDiagnostic
	previousComplete         bool
	timingTerminal           bool
	completed, lost, settled bool
	final                    *Observation
	refusals                 int
	holdReportError          error
	holdPauseConflict        bool
	holdReportRetryAt        time.Time
	holdReportUntil          time.Time
	holdReportBackoff        time.Duration
	lastError                string
	historical, archiveOnly  bool
	archiveRetryAt           time.Time
	archiveFailures          int
	collectionUntil          time.Time
	collectionAbandoned      bool
	collectionReportPending  bool
	collectionPods           map[string]*collectionPodLookup
	evidenceUntil            time.Time
	captures                 map[string]bool
	pending                  map[string]captureJob
	capturing                int
	holds                    map[string]bool
	holdReasons              map[string]string
	holdListened             map[holdPauseKey]holdAttendance
	rerunOffers              rerunOffers
	terminalHoldChecks       map[string]terminalHoldCheck
	terminalHoldsPending     bool
	patchCleanupDone         bool
}

type trackingSeed struct {
	child       *childObservation
	steps       []stepmodel.RunStep
	nodes       []stateport.Node
	completed   bool
	archiveOnly bool
	historical  bool
	timingUntil time.Time
}

func (e *Executor) track(b nativebinding.RunBinding, plan admissioncontract.Plan, seed trackingSeed) {
	e.mu.Lock()
	delete(e.recoveryErrors, b.Workflow.Name)
	if t, ok := e.tracked[b.Workflow.Name]; !ok || t.binding != b {
		t = &tracking{binding: b, plan: plan.Clone(), previous: (stepmodel.RunSummary{Steps: seed.steps}).Clone().Steps, previousNodes: seed.nodes, captures: map[string]bool{}, holds: map[string]bool{}}
		t.child = seed.child
		t.archiveOnly = seed.archiveOnly
		t.historical = seed.historical
		if seed.completed {
			t.completed = true
			if !seed.archiveOnly {
				t.evidenceUntil = e.config.Now().Add(terminalEvidenceGrace)
				e.queue.AddAfter(b.Workflow.Name, terminalEvidenceGrace)
			}
		}
		if seed.child != nil {
			t.final = seed.child.refused
		}
		e.tracked[b.Workflow.Name] = t
		if e.timings != nil && (!seed.archiveOnly || !seed.timingUntil.IsZero()) {
			e.timings.attach(e, b, t.plan)
		}
	}
	e.mu.Unlock()
	e.queue.Add(b.Workflow.Name)
}
func (e *Executor) Untrack(name string) {
	e.forgetObservedHolds(name)
	e.mu.Lock()
	e.untrackTiming(name)
	delete(e.tracked, name)
	delete(e.recoveryErrors, name)
	e.mu.Unlock()
}

func (e *Executor) retire(t *tracking) {
	if e.config.Logs != nil {
		e.config.Logs.KeepFollowing(t.binding.RunID, nil)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	name := t.binding.Workflow.Name
	if e.tracked[name] == t {
		e.forgetObservedHolds(name)
		delete(e.tracked, name)
		delete(e.recoveryErrors, name)
	}
}

// Run consumes recovery and native change notifications through the same queue.
func (e *Executor) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	ctx = context.WithValue(ctx, observationLifetimeKey{}, ctx)
	e.queue.Add("")
	logsDone := e.startCaptures(ctx)
	collectionDone := make(chan struct{})
	sweepDone := make(chan struct{})
	defer func() {
		cancel()
		e.Shutdown()
		<-logsDone
		<-collectionDone
		<-sweepDone
		e.shutdownTiming(ctx)
	}()
	go func() { <-ctx.Done(); e.Shutdown() }()
	go func() { defer close(collectionDone); e.collector.runCollection(ctx) }()
	go func() {
		defer close(sweepDone)
		if e.config.PatchStore == nil || e.config.Runs == nil {
			return
		}
		ticker := time.NewTicker(checkpointSweepInterval)
		defer ticker.Stop()
		e.runCheckpointSweeps(ctx, ticker.C)
	}()
	for {
		name, closed := e.queue.Get()
		if closed {
			return ctx.Err()
		}
		if name == "" {
			if err := e.recover(ctx); err != nil {
				e.logError(ctx, "recovery", err)
				e.queue.AddRateLimited(name)
			} else {
				e.queue.Forget(name)
			}
		} else {
			e.process(ctx, name)
		}
		e.queue.Done(name)
	}
}
func (e *Executor) recover(ctx context.Context) error {
	if e.config.Runs == nil {
		return nil
	}
	var failures []error
	for _, status := range []stepmodel.RunStatus{stepmodel.RunQueued, stepmodel.RunRunning} {
		failures = append(failures, e.recoverStatus(ctx, status))
	}
	return errors.Join(failures...)
}

func (e *Executor) recoverStatus(ctx context.Context, status stepmodel.RunStatus) error {
	q := stateport.RunFilter{Status: status, Limit: 200}
	var failures []error
	for {
		page, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
		rows, err := e.config.Runs.Runs(page, q)
		cancel()
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		for _, r := range rows {
			if r.Origin.NativeUID() != "" {
				if err = e.restore(ctx, r); err != nil {
					failures = append(failures, err)
					e.mu.Lock()
					old := e.recoveryErrors[r.Origin.WorkflowName]
					e.recoveryErrors[r.Origin.WorkflowName] = err.Error()
					e.mu.Unlock()
					if old != err.Error() {
						e.logError(ctx, r.ID, err)
					}
				}
			}
		}
		if len(rows) < q.Limit {
			return errors.Join(failures...)
		}
		q.Cursor = rows[len(rows)-1].ID
	}
}
func (e *Executor) restore(ctx context.Context, r stateport.Run) error {
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	var err error
	r, err = e.config.Runs.Run(ctx, r.ID)
	if err != nil {
		return err
	}
	if scheduledChildRun(r) && terminalChild(r) {
		return nil
	}
	var child *childObservation
	if scheduledChildRun(r) {
		if e.config.ChildRuns == nil {
			return ownership(nil)
		}
		proof, err := e.config.ChildRuns.ChildProof(ctx, r.ID)
		if err != nil {
			return err
		}
		child, err = boundChild(r, proof)
		if err != nil {
			return err
		}
	}
	if r.Origin.Resumed() {
		return e.ApplyResume(ctx, r.ID)
	}
	return e.restoreSnapshot(ctx, r, child)
}

func (e *Executor) restoreSnapshot(ctx context.Context, r stateport.Run, child *childObservation) error {
	if terminalChild(r) {
		b := runBinding(r.Admission, r.RepositoryID, nativebinding.Object{Namespace: r.Admission.Identity.Namespace, Name: r.Origin.WorkflowName, UID: r.Origin.NativeUID()})
		e.track(b, r.Admission.Plan, trackingSeed{child: child, completed: true, archiveOnly: true})
		return nil
	}
	steps, err := e.config.Runs.Steps(ctx, r.ID)
	if err != nil {
		return err
	}
	seed := trackingSeed{steps: steps, child: child, completed: terminalChild(r)}
	if e.config.Progress != nil {
		seed.nodes, err = e.config.Progress.Nodes(ctx, r.ID)
		if err != nil {
			return err
		}

	}
	b := runBinding(r.Admission, r.RepositoryID, nativebinding.Object{Namespace: r.Admission.Identity.Namespace, Name: r.Origin.WorkflowName, UID: r.Origin.NativeUID()})
	e.track(b, r.Admission.Plan, seed)
	return nil
}
func (e *Executor) collectionFailed(t *tracking, err error) {
	if !errors.Is(err, errCollectionPending) && t.refusals < observationAttempts-1 {
		t.refusals++
		e.queue.AddRateLimited(t.binding.Workflow.Name)
		return
	}
	e.archivePending(t, err)
}

func (e *Executor) observationSucceeded(ctx context.Context, t *tracking) {
	t.refusals = 0
	e.queue.Forget(t.binding.Workflow.Name)
	if t.settled || t.lost {
		if !t.lost {
			e.collectFinished(t)
		} else {
			e.dropPatch(ctx, t)
		}
		if err := e.sealTiming(ctx, t); err != nil {
			e.logError(ctx, t.binding.RunID, err)
		}
		e.retire(t)
	}
}
func (e *Executor) observe(ctx context.Context, t *tracking) error {
	var err error
	if t.archiveOnly {
		err = e.observeArchive(ctx, t)
	} else {
		err = e.observeRun(ctx, t)
	}
	timingErr := e.flushTiming(ctx, t, t.completed && !t.timingTerminal)
	if t.completed {
		t.timingTerminal = true
	}
	if timingErr != nil {
		e.logError(ctx, t.binding.RunID, timingErr)
		e.queue.AddAfter(timingQueueKey(t.binding.Workflow.Name), time.Second)
	}
	return err
}

func (e *Executor) observationBudget(t *tracking) time.Duration {
	if t.archiveOnly && !e.collectionExpired(t) {
		return min(e.config.ObservationTimeout, t.collectionUntil.Sub(e.config.Now()))
	}
	if t.completed && !t.archiveOnly && !e.expired(t) {
		return min(e.config.ObservationTimeout, t.evidenceUntil.Sub(e.config.Now()))
	}
	return e.config.ObservationTimeout
}

func (e *Executor) observeRun(ctx context.Context, t *tracking) error {
	if t.final != nil && !t.completed {
		if err := e.publish(ctx, t, *t.final); err != nil {
			return err
		}
	}
	if t.lost {
		return e.reportDeleted(ctx, t)
	}
	w, err := e.Adopt(ctx, t.binding)
	if err != nil {
		return e.adoptionFailed(ctx, t, err)
	}
	pods := e.config.Cache.Pods(w.Name)
	o, err := e.project(ctx, t, w, pods)
	if err != nil {
		return &nativeReadError{err}
	}
	if !t.completed && slices.ContainsFunc(o.Steps, refusedVolumeStep) {
		// Save the deciding facts before shutdown, so startup can finish the refusal
		// even after Argo removes the pending Pod.
		if err := e.saveObservation(ctx, t, o); err != nil {
			return err
		}
		if err := e.Terminate(ctx, t.binding); err != nil {
			return err
		}
		if err := e.publish(ctx, t, o); err != nil {
			return err
		}
	}
	e.timingSnapshot(t, o.workflow, pods)
	holdInput := holdReportInput{graph: holdDiscoveryGraph{workflow: o.workflow, storage: workflowNodeStorage(w)}, pods: pods, steps: o.Steps, diagnostic: o.Diagnostic}
	holdsReady, holdError := e.reportHolds(ctx, t, holdInput)
	holdReportDiagnostic(&o, holdError)
	var terminalError error
	if (t.final != nil || terminalWorkflow(w)) && !t.completed && holdsReady {
		// A reader told the run finished sees its final steps and counts.
		terminalError = errors.Join(e.saveProgress(ctx, t, o), e.publish(ctx, t, o))
	}
	w = o.workflow
	e.capture(ctx, t, w, pods)
	settled := e.evidenceSettled(t, o, pods)
	progressError := e.saveObservation(ctx, t, o)
	t.settled = settled
	err = errors.Join(terminalError, progressError)
	return err
}

func (e *Executor) adoptionFailed(ctx context.Context, t *tracking, err error) error {
	if errors.As(err, new(ErrAbsent)) {
		e.dropPatch(ctx, t)
		t.lost = true
		return e.reportDeleted(ctx, t)
	}
	var foreign *nativebinding.Refusal
	if errors.As(err, &foreign) {
		e.dropPatch(ctx, t)
		t.lost = true
		return e.publish(ctx, t, observationFailure(err))
	}
	return &nativeReadError{err}
}
func (e *Executor) reportDeleted(ctx context.Context, t *tracking) error {
	return e.publish(ctx, t, Observation{Status: stepmodel.RunFailed, Phase: stepmodel.NativeError, Reason: reasonDeleted, Failure: &stepmodel.FailureRecord{Class: stepmodel.FailureUnknown, Retry: stepmodel.RetryHint{Action: stepmodel.RetryNone}}})
}

func (e *Executor) logError(ctx context.Context, id string, err error) {
	if observationCanceledByShutdown(ctx, err) {
		return
	}
	if err == nil {
		e.config.Logger.InfoContext(ctx, "native observation recovered", "run_id", id)
		return
	}
	level := slog.LevelError
	if retryableReadTimeout(err) {
		level = slog.LevelWarn
	}
	e.config.Logger.Log(ctx, level, reasonObserve, "run_id", id, "cause", err)
}

// saveProgress writes the steps and, for a queued run, what it waits for,
// whenever either changed since the last write.
func (e *Executor) saveProgress(ctx context.Context, t *tracking, o Observation) error {
	p := stateport.Progress{Steps: o.Steps, Waiting: o.Reason, Diagnostic: o.Diagnostic}
	if stateport.EqualStepFacts(p.Steps, t.previous) && p.Waiting == t.waiting && reflect.DeepEqual(p.Diagnostic, t.diagnostic) {
		return nil
	}
	if err := e.config.Progress.SaveProgress(ctx, t.binding.RunID, p); err != nil {
		return err
	}
	t.previous, t.waiting = (stepmodel.RunSummary{Steps: p.Steps}).Clone().Steps, p.Waiting
	t.diagnostic = p.Diagnostic.Clone()
	return nil
}
func (e *Executor) saveObservation(ctx context.Context, t *tracking, o Observation) error {
	if err := e.saveProgress(ctx, t, o); err != nil {
		return err
	}
	if !sameNodeFacts(o.Nodes, t.previousNodes) || o.Complete != t.previousComplete {
		if err := e.writeEvidence(ctx, t.binding.RunID, o); err != nil {
			return err
		}
	}
	t.previousNodes, t.previousComplete = o.Nodes, o.Complete
	return nil
}

func (e *Executor) publish(ctx context.Context, t *tracking, o Observation) error {
	if t.completed {
		return nil
	}
	if t.final == nil {
		frozen := o
		frozen.workflow = nil
		t.final = &frozen
	}
	final := *t.final
	if armedPlan(t.plan) {
		final = e.finishContinuity(ctx, t, final, o.workflow)
		// Finish must see the frozen native results, even on the first observation.
		// Evidence completion remains independent of terminal acknowledgement.
		evidence := final
		evidence.Complete = false
		if err := e.writeEvidence(ctx, t.binding.RunID, evidence); err != nil {
			return err
		}
	}
	err := e.config.Reporter.Finished(ctx, t.binding.RunID, final)
	if err == nil {
		e.mu.Lock()
		t.completed = true
		t.evidenceUntil = e.config.Now().Add(terminalEvidenceGrace)
		e.mu.Unlock()
		e.timingDeadline(t)
		e.queue.AddAfter(t.binding.Workflow.Name, terminalEvidenceGrace)
	}
	return err
}

// Native reads may fail while Argo continues; they never consume store refusals.
type nativeReadError struct{ error }

func retryableReadTimeout(err error) bool {
	var read *nativeReadError
	return errors.As(err, &read) && errors.Is(read.error, context.DeadlineExceeded)
}

func observationFailure(cause error) Observation {
	return Observation{Status: stepmodel.RunFailed, Phase: stepmodel.NativeError, Reason: reasonObserve, Detail: cause.Error(), Failure: &stepmodel.FailureRecord{Class: stepmodel.FailureUnknown, Retry: stepmodel.RetryHint{Action: stepmodel.RetryNone}}}
}

func (e *Executor) logObservation(ctx context.Context, t *tracking, err error) {
	if !t.completed || err == nil {
		text := ""
		if err != nil {
			text = err.Error()
		}
		if retryableReadTimeout(err) {
			text = reasonObserve
		}
		if text != t.lastError {
			t.lastError = text
			e.logError(ctx, t.binding.RunID, err)
		}
	}
}
