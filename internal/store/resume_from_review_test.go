package store

import (
	"context"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
	"time"
)

// This exact regression file compiles on the reviewed head. Its deciding
// assertion is the reviewer's rejected fresh native receipt.
func TestReviewUpstreamRetryPersistsFreshAttempt(t *testing.T) {
	s, r := assistFixture(t)
	old := stateport.Node{NodeID: "build", Path: "build", Template: "build", Attempt: 1, PodName: "build-pod", PodUID: "old-pod", Status: stepmodel.StepPassed, Exit: new(0), StartedAt: new(time.Unix(110, 0)), FinishedAt: new(time.Unix(120, 0)), Credential: new(false)}
	requireOK(t, putNodes(t, s, evidenceInput{RunID: r.ID, Nodes: []stateport.Node{old}}))
	q := cycleIntent(r, "test", 1)
	q.Argv, q.TimeoutS, q.FromStep, q.Cycle.Operation = nil, 0, "build", "resume"
	r = cycleWriteForTest(t, s, "operator", q)
	fresh := old
	if opener, ok := any(s).(interface {
		OpenNodeAttempts(context.Context, string, int64, map[string]int) error
	}); ok {
		requireOK(t, opener.OpenNodeAttempts(t.Context(), r.ID, 1, map[string]int{"build": 2}))
		nodes, err := s.Nodes(t.Context(), r.ID)
		requireOK(t, err)
		fresh = nodes[0]
	}
	fresh.PodName, fresh.PodUID = "build-pod", "fresh-pod"
	fresh.Status, fresh.Exit = stepmodel.StepPassed, new(0)
	fresh.StartedAt, fresh.FinishedAt = new(time.Unix(200, 0)), new(time.Unix(210, 0))
	if err := putNodes(t, s, evidenceInput{RunID: r.ID, Nodes: []stateport.Node{fresh}}); err != nil {
		t.Fatalf("fresh successful same-run retry cannot persist native receipt: %v", err)
	}
}
