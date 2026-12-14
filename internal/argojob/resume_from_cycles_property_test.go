package argojob_test

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"testing/quick"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type upstreamCycleSequence []uint8

func (upstreamCycleSequence) Generate(r *rand.Rand, _ int) reflect.Value {
	// Alternate the reset selection while varying sequence length. Every cycle
	// is retry-free; selecting build must preserve the gen receipt unchanged.
	sequence := upstreamCycleSequence{1, 2, 1, 2, 2, 1}
	for range 1 + r.Intn(4) {
		sequence = append(sequence, uint8(1+r.Intn(2)))
	}
	return reflect.ValueOf(sequence)
}

func TestResumeFromStepCycleIdentityProperty(t *testing.T) {
	t.Parallel()
	// Cases stay serial: quick.Check consumes each t.Run result synchronously.
	caseNumber := 0
	property := func(sequence upstreamCycleSequence) bool {
		caseNumber++
		return t.Run(fmt.Sprintf("sequence-%02d", caseNumber), func(t *testing.T) { checkUpstreamCycles(t, sequence) })
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 12, Rand: rand.New(rand.NewSource(2258))}); err != nil {
		t.Fatal(err)
	}
}

func checkUpstreamCycles(t *testing.T, sequence upstreamCycleSequence) {
	t.Helper()
	s, native, id, path := newUpstreamLifecycleFixture(t, nativebinding.Preparation{})
	w := native.Object
	original := w.DeepCopy()
	for i, selection := range sequence {
		from := "gen"
		if selection == 2 {
			from = "build"
		}
		cycle := int64(i + 1)
		t.Logf("cycle=%d from=%s", cycle, from)
		before, err := s.Nodes(t.Context(), id)
		compositionOK(t, err)
		if cycle > 1 {
			w = beginGeneratedUpstreamCycle(t, s, w, upstreamCycleIdentity{id, cycle, from})
			opened, err := s.Nodes(t.Context(), id)
			compositionOK(t, err)
			checkCycleOpening(t, before, opened, upstreamCycleIdentity{id, cycle, from})
			before = opened
		}
		completeGeneratedUpstreamCycle(w, original, from, cycle)
		observed := projectStoredUpstream(t, s, id, w)
		if !observed.Complete {
			t.Fatal("complete native cycle has incomplete evidence", cycle)
		}
		persistCompleteUpstreamCycle(t, s, id, observed)
		s = reopenUpstreamCycle(t, s, path)
		checkStoredCycleIdentity(t, s, before, upstreamCycleIdentity{id, cycle, from})
		// Cold replay and old native snapshots cannot change the accepted identity.
		current, err := s.Nodes(t.Context(), id)
		compositionOK(t, err)
		replay := projectStoredUpstream(t, s, id, w)
		persistCompleteUpstreamCycle(t, s, id, replay)
		oldSnapshot := original.DeepCopy()
		delete(oldSnapshot.Annotations, "oberth.ci/upstream-attempts")
		stale := projectStoredUpstream(t, s, id, oldSnapshot)
		persistOrderObservation(t, s, id, stale)
		after, err := s.Nodes(t.Context(), id)
		compositionOK(t, err)
		if !reflect.DeepEqual(current, after) {
			t.Fatal("replay or old snapshot changed current receipts", cycle)
		}
	}
}

type upstreamCycleIdentity struct {
	run   string
	cycle int64
	from  string
}

func beginGeneratedUpstreamCycle(t *testing.T, s *store.Store, w *wf.Workflow, identity upstreamCycleIdentity) *wf.Workflow {
	t.Helper()
	id, cycle, from := identity.run, identity.cycle, identity.from
	w = w.DeepCopy()
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowRunning, meta.Time{}
	for _, key := range []string{w.Name, "test"} {
		n := w.Status.Nodes[key]
		n.Phase, n.FinishedAt, n.Outputs = wf.NodeRunning, meta.Time{}, nil
		w.Status.Nodes[key] = n
	}
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	compositionOK(t, s.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: id, Revision: r.Revision, Step: "test", NodeID: "test", PodUID: fmt.Sprintf("hold-%d", cycle), Kind: "cycle", FromStep: from, Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: r.Origin.NativeUID(), Generation: cycle}}))
	return argojob.PlanOpenUpstreamCycleForTest(t, argojob.Config{Runs: s, Progress: s}, w, argojob.UpstreamCycleForTest{RunID: id, FromStep: from})
}

func completeGeneratedUpstreamCycle(w, original *wf.Workflow, from string, cycle int64) {
	for _, key := range []string{w.Name, "gen", "build", "test"} {
		if key == "gen" && from == "build" {
			n := w.Status.Nodes[key]
			n.Children = original.Status.Nodes[key].Children
			w.Status.Nodes[key] = n
			continue
		}
		n := original.Status.Nodes[key]
		n.Phase, n.Outputs = wf.NodeSucceeded, &wf.Outputs{ExitCode: new("0")}
		n.StartedAt, n.FinishedAt = meta.NewTime(compositionClock().Add(time.Duration(cycle)*time.Minute)), meta.NewTime(compositionClock().Add(time.Duration(cycle+1)*time.Minute))
		w.Status.Nodes[key] = n
	}
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowSucceeded, meta.NewTime(compositionClock())
}

func checkCycleOpening(t *testing.T, before, opened []stateport.Node, identity upstreamCycleIdentity) {
	t.Helper()
	cycle, from := identity.cycle, identity.from
	for _, old := range before {
		next := cycleNode(t, opened, old.NodeID)
		if old.Path == "gen" && from == "build" {
			if !reflect.DeepEqual(old, next) {
				t.Fatal("retained producer changed", old, next)
			}
			continue
		}
		history := append(slices.Clone(old.History), old)
		history[len(history)-1].History = nil
		if next.RestartCycle != cycle || next.Attempt != old.Attempt+1 || next.Status != stepmodel.StepQueued || !emptyCycleReceipt(next) || !stateport.SameNodeHistory(history, next.History) {
			t.Fatalf("cycle %d did not open a fresh receipt for %s: %+v", cycle, old.NodeID, next)
		}
	}
}

func emptyCycleReceipt(n stateport.Node) bool {
	return n.Exit == nil && n.PodUID == "" && n.StartedAt == nil && n.FinishedAt == nil
}

func checkStoredCycleIdentity(t *testing.T, s *store.Store, opened []stateport.Node, identity upstreamCycleIdentity) {
	t.Helper()
	id, cycle := identity.run, identity.cycle
	nodes, err := s.Nodes(t.Context(), id)
	compositionOK(t, err)
	for _, n := range nodes {
		if n.RestartCycle != cycleNode(t, opened, n.NodeID).RestartCycle {
			t.Fatal("old cycle survived current execution", cycle, n)
		}
		seen := map[int64]bool{n.RestartCycle: true}
		for _, h := range n.History {
			if h.RestartCycle >= cycle || seen[h.RestartCycle] {
				t.Fatal("receipt identity reused", n)
			}
			seen[h.RestartCycle] = true
		}
	}
	for _, n := range opened {
		if !stateport.SameNodeHistory(n.History, cycleNode(t, nodes, n.NodeID).History) {
			t.Fatal("history changed during execution", n.NodeID)
		}
	}
	steps, err := s.Steps(t.Context(), id)
	compositionOK(t, err)
	for _, step := range steps {
		if step.Status != stepmodel.StepPassed {
			t.Fatal("successful native cycle persisted wrong row", cycle, step)
		}
	}
}

func cycleNode(t *testing.T, nodes []stateport.Node, id string) stateport.Node {
	t.Helper()
	for _, n := range nodes {
		if n.NodeID == id {
			return n
		}
	}
	t.Fatal("missing receipt", id)
	return stateport.Node{}
}

func persistCompleteUpstreamCycle(t *testing.T, s *store.Store, id string, observed argojob.Observation) {
	t.Helper()
	seq, err := s.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: id, Nodes: len(observed.Nodes)})
	compositionOK(t, err)
	compositionOK(t, s.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: id, Sequence: seq, Nodes: observed.Nodes}))
	compositionOK(t, s.SaveProgress(t.Context(), id, stateport.Progress{Steps: observed.Steps}))
	compositionOK(t, s.CompleteEvidence(t.Context(), stateport.Action{}, stateport.EvidenceCompletion{RunID: id, Sequence: seq}))
}

func reopenUpstreamCycle(t *testing.T, s *store.Store, path string) *store.Store {
	t.Helper()
	compositionOK(t, s.Close())
	next, err := store.Open(t.Context(), path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	t.Cleanup(func() { compositionOK(t, next.Close()) })
	return next
}
