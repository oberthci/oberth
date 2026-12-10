package argojob

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRetainAttemptNodeUsesCycleBeforeOrdinal(t *testing.T) {
	old := stateport.Node{NodeID: "child", RestartCycle: 2, Attempt: 3, Status: stepmodel.StepPassed}
	stale := stateport.Node{NodeID: "child", RestartCycle: 1, Attempt: 9, Status: stepmodel.StepFailed}
	if got := retainAttemptNode(stale, old); got.RestartCycle != 2 || got.Status != stepmodel.StepPassed {
		t.Fatal("earlier cycle won by ordinal", got)
	}
	if got := retainAttemptNode(old, stale); got.RestartCycle != 2 || got.Status != stepmodel.StepPassed {
		t.Fatal("current cycle lost by ordinal", got)
	}
}

func TestUpstreamProjectionIgnoresEarlierCycleMarker(t *testing.T) {
	old := stateport.Node{NodeID: "child", RestartCycle: 2, Attempt: 3, Status: stepmodel.StepRunning}
	fresh := old
	fresh.Status = stepmodel.StepPassed
	out := Observation{Complete: true, workflow: &wf.Workflow{}, Nodes: []stateport.Node{fresh}}
	projectUpstreamAttempts(&out, []stateport.Node{old}, map[string]upstreamAttempt{"child": {Attempt: 9, Cycle: 1}})
	if len(out.Nodes) != 1 || out.Nodes[0].RestartCycle != 2 || len(out.Nodes[0].History) != 0 {
		t.Fatal("earlier marker advanced a current-cycle receipt", out.Nodes)
	}
}
