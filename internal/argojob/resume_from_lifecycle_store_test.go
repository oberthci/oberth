package argojob_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestResumeFromStepTerminalSuccessorDurableCycle(t *testing.T) {
	s, native, id, path := newUpstreamLifecycleFixture(t, nativebinding.Preparation{})
	w := native.Object
	finishUpstreamWorkflow(w, wf.WorkflowFailed)
	before := projectStoredUpstream(t, s, id, w)
	persistOrderObservation(t, s, id, before)
	old, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	// The first same-run upstream repair has durable receipts before ownership moves.
	compositionOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: id, Revision: old.Revision, Status: stepmodel.RunFailed}))
	old, err = s.Run(t.Context(), id)
	compositionOK(t, err)
	predecessor, err := s.Nodes(t.Context(), id)
	compositionOK(t, err)
	w.Finalizers = nil
	nextID, commit := "successor", "ffffffffffffffffffffffffffffffffffffffff"
	plan, err := newTestExecutor(t, argojob.Config{Runs: s, Progress: s, Workflows: native, Pods: &resumeRecoveryPods{Pods: &nativefake.Pods{}}, Now: compositionClock}).PrepareResume(t.Context(), old, nextID, commit)
	compositionOK(t, err)
	if w.Annotations["oberth.ci/upstream-attempts"] == "" || plan.Workflow.Annotations["oberth.ci/upstream-attempts"] != "" {
		t.Fatal("run-local marker did not stop at ownership transfer")
	}
	request := requestForProgress()
	request.Assist, request.ReceiveID, request.CommitSHA, request.ObjectSHA = new(true), "successor-receive", &commit, commit
	fresh := compositionDocument(t, admissionInput{id: nextID, request: request, document: []byte(upstreamObserverDocument)})
	fresh, err = argoworkflow.ResumeAdmission(fresh, old.Admission)
	compositionOK(t, err)
	body, err := json.Marshal(plan)
	compositionOK(t, err)
	origin := &model.RunOrigin{ResumedFrom: id, ResumeUID: old.Origin.NativeUID(), WorkflowName: old.Origin.WorkflowName, Assisted: true, ResumePlan: body}
	_, err = s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: fresh, Resume: origin}}})
	compositionOK(t, err)
	carried := project(t, argojob.Projection{Plan: old.Admission.Plan, Workflow: plan.Workflow})
	persistOrderObservation(t, s, nextID, carried)
	next, err := s.Run(t.Context(), nextID)
	compositionOK(t, err)
	compositionOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: nextID, Revision: next.Revision, Step: "test", NodeID: "test", PodUID: "successor-test", Kind: "cycle", FromStep: "gen", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: old.Origin.NativeUID(), Generation: 1}}))
	for range 2 {
		compositionOK(t, s.OpenNodeAttempts(t.Context(), nextID, 1, map[string]int{"gen": 2}))
		compositionOK(t, s.Close())
		s, err = store.Open(t.Context(), path, store.DefaultOptions(compositionClock))
		compositionOK(t, err)
		t.Cleanup(func() { compositionOK(t, s.Close()) })
		prior, err := s.Nodes(t.Context(), id)
		compositionOK(t, err)
		if !reflect.DeepEqual(prior, predecessor) {
			t.Fatal("successor changed predecessor receipts")
		}
		nodes, err := s.Nodes(t.Context(), nextID)
		compositionOK(t, err)
		found := false
		for _, n := range nodes {
			if n.NodeID == "gen" {
				found = true
				if n.Attempt != 2 || n.RestartCycle != 1 || len(n.History) != 1 || n.History[0].RestartCycle != 0 {
					t.Fatal("successor cycle or replay lost its scope", n)
				}
			}
		}
		if !found {
			t.Fatal("successor lost carried producer")
		}
	}
}

func projectStoredUpstream(t *testing.T, s *store.Store, id string, w *wf.Workflow) argojob.Observation {
	t.Helper()
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	steps, err := s.Steps(t.Context(), id)
	compositionOK(t, err)
	nodes, err := s.Nodes(t.Context(), id)
	compositionOK(t, err)
	return project(t, argojob.Projection{RunID: id, Plan: r.Admission.Plan, Workflow: w, Previous: steps, PreviousNodes: nodes})
}

func finishUpstreamWorkflow(w *wf.Workflow, phase wf.WorkflowPhase) {
	w.Status.Phase, w.Status.FinishedAt = phase, meta.NewTime(compositionClock())
	for id, n := range w.Status.Nodes {
		n.Phase, n.Outputs = wf.NodeSucceeded, &wf.Outputs{ExitCode: new("0")}
		if phase == wf.WorkflowFailed && (id == "test" || id == w.Name) {
			n.Phase, n.Outputs = wf.NodeFailed, &wf.Outputs{ExitCode: new("7")}
		}
		n.StartedAt, n.FinishedAt = meta.NewTime(compositionClock().Add(-time.Minute)), meta.NewTime(compositionClock())
		w.Status.Nodes[id] = n
	}
}
