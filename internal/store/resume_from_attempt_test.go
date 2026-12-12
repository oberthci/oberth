package store

import (
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"reflect"
	"testing"
	"time"
)

// The review reproduction now enters the authorized attempt boundary instead
// of treating a replacement Pod UID as permission to erase a terminal receipt.
func TestUpstreamAttemptHistoryPersistsFreshAttempt(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPassed, stepmodel.StepFailed} {
		t.Run(string(status), func(t *testing.T) {
			checkUpstreamReceipt(t, status)
		})
	}
}

func checkUpstreamReceipt(t *testing.T, status stepmodel.StepStatus) {
	s, r := assistFixture(t)
	old := stateport.Node{NodeID: "build", Path: "build", Template: "build", Attempt: 1, PodName: "build-pod", PodUID: "old-pod", Status: stepmodel.StepPassed, Exit: new(0), StartedAt: new(time.Unix(110, 0).UTC()), FinishedAt: new(time.Unix(120, 0).UTC()), Credential: new(false)}
	requireOK(t, putNodes(t, s, evidenceInput{RunID: r.ID, Nodes: []stateport.Node{old}}))
	// Neither an unaccepted restart nor a changed physical Pod opens an attempt.
	if err := s.OpenNodeAttempts(t.Context(), r.ID, 1, map[string]int{"build": 2}); err == nil {
		t.Fatal("restart without accepted assistance")
	}
	fresh := old
	fresh.PodUID = "fresh-pod"
	fresh.PodReplaced = true
	fresh.StartedAt = new(time.Unix(200, 0).UTC())
	fresh.FinishedAt = new(time.Unix(210, 0).UTC())
	if err := putNodes(t, s, evidenceInput{RunID: r.ID, Nodes: []stateport.Node{fresh}}); err == nil {
		t.Fatal("same attempt overwrote terminal receipt")
	}
	q := cycleIntent(r, "test", 1)
	q.Argv, q.TimeoutS, q.FromStep, q.Cycle.Operation = nil, 0, "build", "resume"
	r = cycleWriteForTest(t, s, "operator", q)
	watch := s.Subscribe(stateport.ChangeScope{Runs: []string{r.ID}})
	defer watch.Close()
	unrelated := s.Subscribe(stateport.ChangeScope{Runs: []string{"another-run"}})
	defer unrelated.Close()
	requireOK(t, s.OpenNodeAttempts(t.Context(), r.ID, 1, map[string]int{"build": 2}))
	assertHint(t, watch, true)
	assertHint(t, unrelated, false)
	// Crash/replay cannot manufacture attempt 3, reset a running 2 or wake readers.
	requireOK(t, s.OpenNodeAttempts(t.Context(), r.ID, 1, map[string]int{"build": 2}))
	assertHint(t, watch, false)
	nodes, err := s.Nodes(t.Context(), r.ID)
	requireOK(t, err)
	if len(nodes) != 1 || nodes[0].Attempt != 2 || nodes[0].Status != stepmodel.StepQueued || len(nodes[0].History) != 1 || !stateport.SameNodeHistory(nodes[0].History, []stateport.Node{old}) {
		t.Fatal("old receipt lost at reset", nodes)
	}
	fresh = nodes[0]
	fresh.PodUID, fresh.PodName = "fresh-pod", old.PodName
	fresh.StartedAt, fresh.FinishedAt = new(time.Unix(200, 0).UTC()), new(time.Unix(210, 0).UTC())
	fresh.Status, fresh.Exit = status, new(0)
	if status == stepmodel.StepFailed {
		fresh.Exit = new(7)
	}
	requireOK(t, putNodes(t, s, evidenceInput{RunID: r.ID, Nodes: []stateport.Node{fresh}}))
	requireOK(t, s.OpenNodeAttempts(t.Context(), r.ID, 1, map[string]int{"build": 2}))
	checkUpstreamHistory(t, s, r, fresh)
}

func checkUpstreamHistory(t *testing.T, s *Store, r stateport.Run, fresh stateport.Node) {
	if err := putNodes(t, s, evidenceInput{RunID: r.ID, Nodes: fresh.History}); err == nil {
		t.Fatal("stale attempt was accepted")
	}
	tampered := fresh
	tampered.History = nil
	if err := putNodes(t, s, evidenceInput{RunID: r.ID, Nodes: []stateport.Node{tampered}}); err == nil {
		t.Fatal("old history erased")
	}
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), s.path, testOptions())
	requireOK(t, err)
	defer reopened.Close()
	nodes, err := reopened.Nodes(t.Context(), r.ID)
	requireOK(t, err)
	if !reflect.DeepEqual(nodes, []stateport.Node{fresh}) {
		t.Fatal("restart lost attempt receipts", nodes)
	}
	r, err = reopened.Run(t.Context(), r.ID)
	requireOK(t, err)
	if !r.Origin.HasAssistance() {
		t.Fatal("rerun became evidence")
	}
}
