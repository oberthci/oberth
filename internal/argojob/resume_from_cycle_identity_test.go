package argojob

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeAttemptUsesNewestCycle(t *testing.T) {
	for _, test := range []struct {
		name    string
		markers map[string]upstreamAttempt
		want    upstreamAttempt
	}{
		{"ordinary", nil, upstreamAttempt{Attempt: 2}},
		{"new-child", map[string]upstreamAttempt{"parent": {Attempt: 3, Cycle: 2}}, upstreamAttempt{Attempt: 4, Cycle: 2}},
		{"current-child", map[string]upstreamAttempt{"parent": {Attempt: 3, Cycle: 2}, "child": {Attempt: 9, Cycle: 2}}, upstreamAttempt{Attempt: 9, Cycle: 2}},
		{"stale-child", map[string]upstreamAttempt{"parent": {Attempt: 3, Cycle: 2}, "child": {Attempt: 9, Cycle: 1}}, upstreamAttempt{Attempt: 10, Cycle: 2}},
		{"stale-inner-parent", map[string]upstreamAttempt{"outer": {Attempt: 4, Cycle: 3}, "parent": {Attempt: 3, Cycle: 2}, "child": {Attempt: 9, Cycle: 1}}, upstreamAttempt{Attempt: 10, Cycle: 3}},
	} {
		t.Run(test.name, func(t *testing.T) {
			paths := nativePaths{"child": {name: "gen", order: []int{1}}}
			retries := map[string]retryPrefix{"pipeline.gen(0)(1)": {nodeID: "parent", parent: "pipeline.gen(0)"}, "pipeline.gen(0)": {nodeID: "outer", parent: "pipeline.gen"}}
			got := nativeAttempt(wf.NodeStatus{ID: "child", Name: "pipeline.gen(0)(1)"}, paths, retries, test.markers)
			if got != test.want {
				t.Fatalf("attempt=%+v want=%+v", got, test.want)
			}
		})
	}
}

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

func TestUpstreamResetScopesDurableReceipts(t *testing.T) {
	w, plan, hold := upstreamGraph()
	markers := map[string]upstreamAttempt{"absent-other": {Attempt: 8, Cycle: 1}, "other": {Attempt: 2, Cycle: 1}}
	if err := saveUpstreamAttempts(w, markers); err != nil {
		t.Fatal(err)
	}
	nodes := []stateport.Node{
		{NodeID: "absent-gen-child", Path: "gen", Order: []int{2}, Attempt: 7, RestartCycle: 1},
		{NodeID: "absent-nested", Path: "gen.compile", Attempt: 3, RestartCycle: 1},
		{NodeID: "absent-other", Path: "other", Attempt: 8, RestartCycle: 1},
		{NodeID: "other", Path: "other", Attempt: 2, RestartCycle: 1},
	}
	retry, _, err := planFromStep(t.Context(), w, fromStepInput{plan, hold, "gen", nodes})
	if err != nil {
		t.Fatal(err)
	}
	if err = bindUpstreamAttempts(retry, "cycle-2"); err != nil {
		t.Fatal(err)
	}
	got, err := upstreamAttempts(retry)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		want := markers[n.NodeID]
		if n.Path == "gen" || n.Path == "gen.compile" {
			want = upstreamAttempt{Attempt: n.Attempt + 1, Cycle: 2}
		}
		if got[n.NodeID] != want {
			t.Fatalf("receipt %s: got=%+v want=%+v", n.NodeID, got[n.NodeID], want)
		}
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

func TestUpstreamResetIncludesRetryAncestors(t *testing.T) {
	w, plan, hold := upstreamGraph()
	producer := w.Status.Nodes["gen"]
	producer.Type, producer.Children = wf.NodeTypeRetry, []string{"outer-0"}
	w.Status.Nodes["gen"] = producer
	w.Status.Nodes["outer-0"] = wf.NodeStatus{ID: "outer-0", Name: "pipeline.gen(0)", Type: wf.NodeTypeDAG, Phase: wf.NodeSucceeded, BoundaryID: "pipeline", Children: []string{"compile"}}
	w.Status.Nodes["compile"] = wf.NodeStatus{ID: "compile", Name: "pipeline.gen(0).compile", Type: wf.NodeTypeRetry, Phase: wf.NodeSucceeded, BoundaryID: "outer-0", Children: []string{"compile-0"}}
	w.Status.Nodes["compile-0"] = wf.NodeStatus{ID: "compile-0", Name: "pipeline.gen(0).compile(0)", Type: wf.NodeTypePod, TemplateName: "leaf", Phase: wf.NodeSucceeded, BoundaryID: "outer-0", Children: []string{"build"}}
	for i := range plan.Entries {
		if plan.Entries[i].Path == "gen" {
			plan.Entries[i].Path = "gen.compile"
		}
	}
	markers := map[string]upstreamAttempt{"old-compile": {Attempt: 3, Cycle: 1}, "missing-current-compile": {Attempt: 3, Cycle: 1}}
	if err := saveUpstreamAttempts(w, markers); err != nil {
		t.Fatal(err)
	}
	previous := []stateport.Node{
		{NodeID: "old-compile", Path: "gen.compile", Order: []int{1, 0}, Attempt: 3, RestartCycle: 1},
		{NodeID: "missing-current-compile", Path: "gen.compile", Order: []int{0, 1}, Attempt: 3, RestartCycle: 1},
	}
	retry, _, err := planFromStep(t.Context(), w, fromStepInput{plan, hold, "gen.compile", previous})
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := retry.Status.Nodes["gen"]; !kept {
		t.Fatal("fixture: enclosing retry reset")
	}
	if err = bindUpstreamAttempts(retry, "cycle-2"); err != nil {
		t.Fatal(err)
	}
	got, err := upstreamAttempts(retry)
	if err != nil {
		t.Fatal(err)
	}
	if got["old-compile"] != (upstreamAttempt{Attempt: 4, Cycle: 2}) {
		t.Fatal("reset ancestor may recreate an old outer child", got["old-compile"])
	}
	if got["missing-current-compile"] != (upstreamAttempt{Attempt: 4, Cycle: 2}) {
		t.Fatal("selected retry subtree omitted absent child", got["missing-current-compile"])
	}
}

func TestNativeAttemptInheritsEnclosingRetryCycle(t *testing.T) {
	n := wf.NodeStatus{ID: "inner", Name: "pipeline.gen(1).compile"}
	paths := nativePaths{"inner": {name: "gen.compile", order: []int{1}}}
	retries := map[string]retryPrefix{"pipeline.gen(1)": {nodeID: "outer", parent: "pipeline.gen"}}
	attempts := map[string]upstreamAttempt{"outer": {Attempt: 4, Cycle: 3}, "inner": {Attempt: 3, Cycle: 1}}
	if got := nativeAttempt(n, paths, retries, attempts); got != (upstreamAttempt{Attempt: 5, Cycle: 3}) {
		t.Fatal("descendant used old marker instead of enclosing cycle", got)
	}
}

func TestUpstreamResetScopesNativeRetryAncestry(t *testing.T) {
	w, _, _ := upstreamGraph()
	parent := w.Status.Nodes["gen"]
	parent.Type, parent.Children = wf.NodeTypeRetry, []string{"outer-0"}
	w.Status.Nodes["gen"] = parent
	w.Status.Nodes["outer-0"] = wf.NodeStatus{ID: "outer-0", Name: "pipeline.gen(0)", Type: wf.NodeTypeDAG, Phase: wf.NodeSucceeded}
	w.Status.Nodes["compile"] = wf.NodeStatus{ID: "compile", Name: "pipeline.gen(0).compile", Type: wf.NodeTypeRetry, Phase: wf.NodeSucceeded}
	retry := w.DeepCopy()
	delete(retry.Status.Nodes, "compile")
	nodes := []stateport.Node{{NodeID: "selected", Path: "gen.compile", Order: []int{0, 1}, Attempt: 3, RestartCycle: 1}, {NodeID: "unrelated", Path: "gen.compile", Order: []int{1, 1}, Attempt: 3, RestartCycle: 1}}
	if err := markUpstreamAttempts(w, retry, nodes); err != nil {
		t.Fatal(err)
	}
	if err := bindUpstreamAttempts(retry, "cycle-2"); err != nil {
		t.Fatal(err)
	}
	got, err := upstreamAttempts(retry)
	if err != nil {
		t.Fatal(err)
	}
	if got["selected"] != (upstreamAttempt{Attempt: 4, Cycle: 2}) {
		t.Fatal("selected absent child not opened", got)
	}
	if _, ok := got["unrelated"]; ok {
		t.Fatal("unchanged retry ancestry was reset", got)
	}
}

func TestUpstreamResetIncludesRunningRetryAncestor(t *testing.T) {
	w, _, _ := upstreamGraph()
	parent := w.Status.Nodes["gen"]
	parent.Type, parent.Phase, parent.Children = wf.NodeTypeRetry, wf.NodeRunning, []string{"outer-0"}
	w.Status.Nodes["gen"] = parent
	w.Status.Nodes["outer-0"] = wf.NodeStatus{ID: "outer-0", Name: "pipeline.gen(0)", Type: wf.NodeTypeDAG, Phase: wf.NodeRunning}
	w.Status.Nodes["compile"] = wf.NodeStatus{ID: "compile", Name: "pipeline.gen(0).compile", Type: wf.NodeTypeRetry, Phase: wf.NodeSucceeded}
	if err := saveUpstreamAttempts(w, map[string]upstreamAttempt{"gen": {Attempt: 2, Cycle: 1}}); err != nil {
		t.Fatal(err)
	}
	retry := w.DeepCopy()
	delete(retry.Status.Nodes, "compile")
	nodes := []stateport.Node{{NodeID: "outer-sibling", Path: "gen.compile", Order: []int{1, 1}, Attempt: 3, RestartCycle: 1}}
	if err := markUpstreamAttempts(w, retry, nodes); err != nil {
		t.Fatal(err)
	}
	if err := bindUpstreamAttempts(retry, "cycle-2"); err != nil {
		t.Fatal(err)
	}
	got, err := upstreamAttempts(retry)
	if err != nil {
		t.Fatal(err)
	}
	if got["gen"] != (upstreamAttempt{Attempt: 3, Cycle: 2}) || got["outer-sibling"] != (upstreamAttempt{Attempt: 4, Cycle: 2}) {
		t.Fatal("running ancestor may recreate a retained sibling", got)
	}
}
