package argojob_test

import (
	"encoding/json"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"strconv"
	"time"
)

// Exercise the real observer, durable store and cold-start seed after the
// explicit dispatch boundary. Native planning/dispatch is pinned separately.
func TestResumeFromStepDurableObserverRestart(t *testing.T) {
	for _, phase := range []wf.NodePhase{wf.NodeRunning, wf.NodeFailed, wf.NodeSucceeded} {
		t.Run(string(phase), func(t *testing.T) { checkUpstreamDurableObserver(t, phase) })
	}
}

func checkUpstreamDurableObserver(t *testing.T, phase wf.NodePhase) {
	t.Helper()
	s, native, id := newUpstreamDurableFixture(t)
	w := native.Object
	pod := freshUpstreamNative(w, phase)
	cache := &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}
	c := argojob.Config{Runs: s, Progress: s, Workflows: native, Cache: cache, Now: compositionClock, Reporter: &reportSpy{}}
	for range 2 {
		observer := newTestExecutor(t, c)
		compositionOK(t, observer.RecoverChildrenForTest(t.Context()))
		observer.ProcessForTest(t.Context(), w.Name)
		checkUpstreamStored(t, s, id, phase)
	}
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	if !r.Origin.HasAssistance() {
		t.Fatal("upstream rerun became evidence")
	}
	if err = s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed, ProjectCI: true}); err == nil {
		t.Fatal("assisted rerun became CI evidence")
	}
}

const upstreamObserverDocument = `{"apiVersion":"argoproj.io/v1alpha1","kind":"Workflow","spec":{"entrypoint":"main","templates":[{"name":"main","dag":{"tasks":[{"name":"gen","template":"leaf"},{"name":"build","template":"leaf","dependencies":["gen"]},{"name":"test","template":"leaf","dependencies":["build"]}]}},{"name":"leaf","container":{"image":"example.test/build:1","command":["true"]}}]}}`

func newUpstreamDurableFixture(t *testing.T) (*store.Store, *nativefake.Workflows, string) {
	t.Helper()
	s, native, id, _ := newUpstreamLifecycleFixture(t, nativebinding.Preparation{})
	return s, native, id
}

func newUpstreamLifecycleFixture(t *testing.T, preparation nativebinding.Preparation) (*store.Store, *nativefake.Workflows, string, string) {
	t.Helper()
	s, path := compositionStorePath(t)
	request := requestForProgress()
	request.Assist = new(true)
	registerCompositionRepository(t, s, request.Repo)
	document := []byte(upstreamObserverDocument)
	p := compositionDocument(t, admissionInput{id: "upstream-observe", request: request, document: document, preparation: preparation})
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &nativefake.Workflows{}
	b, err := newTestExecutor(t, argojob.Config{Runs: s, Workflows: native}).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	pods := seedUpstreamNative(w)
	before := project(t, argojob.Projection{Plan: p.View().Plan, Workflow: w, Pods: pods})
	persistOrderObservation(t, s, b.RunID, before)
	r, err := s.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	q := stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: "test", NodeID: "test", PodUID: string(pods[2].UID), Kind: "cycle", FromStep: "gen", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: b.Workflow.UID, Generation: 1}}
	compositionOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, q))
	selected := map[string]int{"gen": 2}
	for _, n := range before.Nodes {
		selected[n.NodeID] = n.Attempt + 1
	}
	compositionOK(t, s.OpenNodeAttempts(t.Context(), r.ID, 1, selected))
	if err = s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: before.Steps}); err == nil {
		t.Fatal("stale pre-restart projection restored green rows")
	}
	markers := map[string]map[string]int{}
	for id, attempt := range selected {
		markers[id] = map[string]int{"Attempt": attempt, "Cycle": 1}
	}
	marker, err := json.Marshal(markers)
	compositionOK(t, err)
	w.Annotations["oberth.ci/upstream-attempts"] = string(marker)
	return s, native, r.ID, path
}

func seedUpstreamNative(w *wf.Workflow) []*core.Pod {
	w.Status.Phase = wf.WorkflowRunning
	w.Status.Nodes = wf.Nodes{w.Name: {ID: w.Name, Name: w.Name, Type: wf.NodeTypeDAG, TemplateName: "main", Phase: wf.NodeRunning, Children: []string{"gen"}}}
	pods := []*core.Pod{}
	for i, id := range []string{"gen", "build", "test"} {
		n := nativeNode(id, "."+id, wf.NodeSucceeded, int64(110+i*10))
		n.Name, n.TemplateName, n.BoundaryID = w.Name+"."+id, "leaf", w.Name
		n.Outputs = &wf.Outputs{ExitCode: new("0")}
		if id == "gen" {
			n.Children = []string{"build"}
		}
		if id == "build" {
			n.Children = []string{"test"}
		}
		if id == "test" {
			n.Phase, n.FinishedAt, n.Outputs = wf.NodeRunning, meta.Time{}, nil
		}
		w.Status.Nodes[id] = n
		pod := nativePod(w, n, 0)
		if id == "test" {
			pod.Status.ContainerStatuses = nil
		}
		pods = append(pods, pod)
	}
	return pods
}

func freshUpstreamNative(w *wf.Workflow, phase wf.NodePhase) *core.Pod {
	fresh := w.Status.Nodes["gen"]
	fresh.Phase, fresh.StartedAt, fresh.FinishedAt, fresh.Outputs = phase, meta.NewTime(compositionClock()), meta.Time{}, nil
	code := 0
	if phase != wf.NodeRunning {
		if phase == wf.NodeFailed {
			code = 7
		}
		fresh.FinishedAt = meta.NewTime(compositionClock().Add(5 * time.Second))
		fresh.Outputs = &wf.Outputs{ExitCode: new(strconv.Itoa(code))}
	}
	w.Status.Nodes = wf.Nodes{w.Name: w.Status.Nodes[w.Name], "gen": fresh}
	pod := nativePod(w, fresh, int32(code))
	pod.UID = "fresh-gen"
	if phase == wf.NodeRunning {
		pod.Status.ContainerStatuses = nil
	}
	return pod
}

func checkUpstreamStored(t *testing.T, s *store.Store, id string, phase wf.NodePhase) {
	steps, err := s.Steps(t.Context(), id)
	compositionOK(t, err)
	want := map[wf.NodePhase]stepmodel.StepStatus{wf.NodeRunning: stepmodel.StepRunning, wf.NodeFailed: stepmodel.StepFailed, wf.NodeSucceeded: stepmodel.StepPassed}[phase]
	if steps[0].Status != want || len(steps[0].Attempts) != 2 || steps[0].Attempts[1].Attempt != 2 {
		t.Fatal("run_get/UI lost fresh state across observer restart", steps)
	}
	nodes, err := s.Nodes(t.Context(), id)
	compositionOK(t, err)
	for _, n := range nodes {
		if n.NodeID == "gen" && (n.Status != want || len(n.History) != 1 || n.History[0].Status != stepmodel.StepPassed || n.PodUID != "fresh-gen") {
			t.Fatal("durable native receipt lost", n)
		}
	}
}
