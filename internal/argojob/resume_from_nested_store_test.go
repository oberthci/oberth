package argojob_test

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const nestedUpstreamDocument = `{"apiVersion":"argoproj.io/v1alpha1","kind":"Workflow","spec":{"entrypoint":"main","templates":[{"name":"main","dag":{"tasks":[{"name":"setup","template":"leaf"},{"name":"gen","template":"producer","dependencies":["setup"]},{"name":"build","template":"leaf","dependencies":["gen"]},{"name":"test","template":"leaf","dependencies":["build"]}]}},{"name":"producer","retryStrategy":{"limit":"2"},"dag":{"tasks":[{"name":"compile","template":"leaf"}]}},{"name":"leaf","retryStrategy":{"limit":"2"},"container":{"image":"example.test/build:1","command":["true"]}}]}}`

type nestedCycle struct {
	from         string
	outer, inner int
}

func TestResumeFromStepNestedCycleStoreScopes(t *testing.T) {
	s, w, id, path := newNestedUpstreamFixture(t)
	operations := []nestedCycle{{"setup", 1, 1}, {"gen.compile", 2, 2}, {"setup", 2, 1}, {"setup", 1, 1}, {"gen.compile", 1, 2}}
	for i, operation := range operations {
		cycle := int64(i + 1)
		old, err := s.Nodes(t.Context(), id)
		compositionOK(t, err)
		acceptNestedUpstreamCycle(t, s, stateport.HoldAction{RunID: id, FromStep: operation.from, Cycle: &stateport.AssistCycleChange{Generation: cycle}})
		w.Status.Phase, w.Status.FinishedAt = wf.WorkflowRunning, meta.Time{}
		for _, key := range []string{w.Name, "test"} {
			n := w.Status.Nodes[key]
			n.Phase, n.Outputs, n.FinishedAt = wf.NodeRunning, nil, meta.Time{}
			w.Status.Nodes[key] = n
		}
		retry := argojob.PlanOpenUpstreamCycleForTest(t, argojob.Config{Runs: s, Progress: s}, w, argojob.UpstreamCycleForTest{RunID: id, FromStep: operation.from})
		opened, err := s.Nodes(t.Context(), id)
		compositionOK(t, err)
		checkNestedUpstreamOpening(t, old, opened, operation)
		finishNestedUpstreamCycle(retry, w, operation, cycle)
		observed := projectStoredUpstream(t, s, id, retry)
		if !observed.Complete {
			t.Fatal("unused nested retry branch never closes", cycle)
		}
		persistCompleteUpstreamCycle(t, s, id, observed)
		s = reopenUpstreamCycle(t, s, path)
		replay := projectStoredUpstream(t, s, id, retry)
		if !replay.Complete {
			t.Fatal("nested completion lost on reopen", cycle)
		}
		persistCompleteUpstreamCycle(t, s, id, replay)
		saved, err := s.Nodes(t.Context(), id)
		compositionOK(t, err)
		for _, n := range opened {
			if !stateport.SameNodeHistory(n.History, cycleNode(t, saved, n.NodeID).History) {
				t.Fatal("nested history changed", cycle, n.NodeID)
			}
		}
		steps, err := s.Steps(t.Context(), id)
		compositionOK(t, err)
		for _, row := range steps {
			if row.Status != stepmodel.StepPassed {
				t.Fatal("nested retry produced wrong public row", cycle, row)
			}
		}
		w = retry
	}
}

func newNestedUpstreamFixture(t *testing.T) (*store.Store, *wf.Workflow, string, string) {
	t.Helper()
	s, path := compositionStorePath(t)
	request := requestForProgress()
	request.Assist = new(true)
	registerCompositionRepository(t, s, request.Repo)
	p := compositionDocument(t, admissionInput{id: "nested-upstream", request: request, document: []byte(nestedUpstreamDocument)})
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &nativefake.Workflows{}
	b, err := argojob.New(argojob.Config{Runs: s, Workflows: native}).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	seedNestedUpstream(w, nestedCycle{outer: 2, inner: 2}, 0)
	before := project(t, argojob.Projection{Plan: p.View().Plan, Workflow: w})
	persistOrderObservation(t, s, b.RunID, before)
	return s, w, b.RunID, path
}

func acceptNestedUpstreamCycle(t *testing.T, s *store.Store, q stateport.HoldAction) {
	t.Helper()
	r, err := s.Run(t.Context(), q.RunID)
	compositionOK(t, err)
	q.Revision, q.Step, q.NodeID, q.Kind = r.Revision, "test", "test", "cycle"
	q.PodUID = fmt.Sprintf("nested-hold-%d", q.Cycle.Generation)
	q.Cycle.Operation, q.Cycle.NativeUID = "resume", r.Origin.NativeUID()
	compositionOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, q))
}

func checkNestedUpstreamOpening(t *testing.T, old, opened []stateport.Node, operation nestedCycle) {
	t.Helper()
	for _, n := range old {
		next := cycleNode(t, opened, n.NodeID)
		selected := operation.from == "setup" || n.Path != "setup"
		if !selected {
			if !reflect.DeepEqual(next, n) {
				t.Fatal("inner rerun reopened a different outer branch", n, next)
			}
			continue
		}
		history := append(slices.Clone(n.History), n)
		history[len(history)-1].History = nil
		if next.RestartCycle <= n.RestartCycle || next.Attempt != n.Attempt+1 || next.Status != stepmodel.StepQueued || !stateport.SameNodeHistory(history, next.History) {
			t.Fatal("nested reset omitted fresh receipt", n, next)
		}
	}
}

func finishNestedUpstreamCycle(retry, old *wf.Workflow, operation nestedCycle, cycle int64) {
	finished := old.DeepCopy()
	seedNestedUpstream(finished, operation, cycle)
	for id, n := range finished.Status.Nodes {
		if _, kept := retry.Status.Nodes[id]; kept {
			if previous, exists := old.Status.Nodes[id]; exists {
				previous.Phase, previous.Children = n.Phase, n.Children
				n = previous
			}
		}
		retry.Status.Nodes[id] = n
	}
	root := retry.Status.Nodes[retry.Name]
	root.Phase = wf.NodeSucceeded
	retry.Status.Nodes[retry.Name] = root
	retry.Status.Phase = wf.WorkflowSucceeded
}

func seedNestedUpstream(w *wf.Workflow, operation nestedCycle, cycle int64) {
	w.Status.Nodes = wf.Nodes{}
	seed := nestedNativeSeed{w, cycle}
	root := seed.node(w.Name, w.Name, wf.NodeTypeDAG)
	root.BoundaryID, root.Children = "", []string{"setup"}
	w.Status.Nodes[root.ID] = root
	for _, key := range []string{"setup", "build", "test"} {
		n := seed.node(key, w.Name+"."+key, wf.NodeTypePod)
		if key == "setup" {
			n.Children = []string{"gen"}
		}
		if key == "build" {
			n.Children = []string{"test"}
		}
		w.Status.Nodes[key] = n
	}
	parent := seed.node("gen", w.Name+".gen", wf.NodeTypeRetry)
	for outer := range operation.outer {
		outerID := fmt.Sprintf("gen-%d", outer)
		branch := seed.node(outerID, fmt.Sprintf("%s.gen(%d)", w.Name, outer), wf.NodeTypeDAG)
		compileID := fmt.Sprintf("compile-%d", outer)
		branch.Children = []string{compileID}
		inner := seed.node(compileID, branch.Name+".compile", wf.NodeTypeRetry)
		inner.BoundaryID = outerID
		for child := range operation.inner {
			leaf := seed.node(fmt.Sprintf("compile-%d-%d", outer, child), fmt.Sprintf("%s(%d)", inner.Name, child), wf.NodeTypePod)
			leaf.BoundaryID, leaf.Children, leaf.NodeFlag = outerID, []string{"build"}, &wf.NodeFlag{Retried: true}
			if outer < operation.outer-1 || child < operation.inner-1 {
				leaf.Phase, leaf.Outputs = wf.NodeFailed, &wf.Outputs{ExitCode: new("7")}
			}
			inner.Children = append(inner.Children, leaf.ID)
			w.Status.Nodes[leaf.ID] = leaf
		}
		if outer < operation.outer-1 {
			branch.Phase, inner.Phase = wf.NodeFailed, wf.NodeFailed
		}
		w.Status.Nodes[branch.ID], w.Status.Nodes[inner.ID] = branch, inner
		parent.Children = append(parent.Children, branch.ID)
	}
	w.Status.Nodes[parent.ID] = parent
	w.Status.Phase = wf.WorkflowSucceeded
}

type nestedNativeSeed struct {
	workflow *wf.Workflow
	cycle    int64
}

func (seed nestedNativeSeed) node(id, name string, kind wf.NodeType) wf.NodeStatus {
	w := seed.workflow
	start := compositionClock().Add(time.Duration(seed.cycle) * time.Minute)
	return wf.NodeStatus{ID: id, Name: name, Type: kind, TemplateName: "leaf", Phase: wf.NodeSucceeded, BoundaryID: w.Name, StartedAt: meta.NewTime(start), FinishedAt: meta.NewTime(start.Add(time.Second)), Outputs: &wf.Outputs{ExitCode: new("0")}}
}
