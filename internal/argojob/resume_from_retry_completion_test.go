package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type retryCompletionFixture struct {
	w           *wf.Workflow
	parent      wf.NodeStatus
	old, opened stateport.Node
	attempts    map[string]upstreamAttempt
}

func newRetryCompletionFixture() retryCompletionFixture {
	w, _, _ := upstreamGraph()
	parent := w.Status.Nodes["gen"]
	parent.Type, parent.Phase, parent.Children = wf.NodeTypeRetry, wf.NodeSucceeded, []string{"gen-0"}
	child := parent
	child.ID, child.Name, child.Type, child.Outputs = "gen-0", "pipeline.gen(0)", wf.NodeTypePod, &wf.Outputs{ExitCode: new("0")}
	child.Children = nil
	child.StartedAt, child.FinishedAt = meta.NewTime(time.Unix(200, 0)), meta.NewTime(time.Unix(210, 0))
	w.Status.Nodes = wf.Nodes{"gen": parent, "gen-0": child}
	old := stateport.Node{NodeID: "gen-1", Path: "gen", Template: "leaf", Boundary: "pipeline", Order: []int{1}, Attempt: 2, Status: stepmodel.StepPassed, Exit: new(0), Credential: new(false)}
	return retryCompletionFixture{w: w, parent: parent, old: old, opened: stateport.NextNodeAttempt(old, 3, 1), attempts: map[string]upstreamAttempt{"gen": {Attempt: 2, Cycle: 1}, "gen-0": {Attempt: 2, Cycle: 1}, "gen-1": {Attempt: 3, Cycle: 1}}}
}

func TestResumeFromStepRetryCompletionRequiresNativeProof(t *testing.T) {
	for _, test := range []struct {
		name     string
		change   func(*retryCompletionFixture)
		complete bool
	}{
		{"success", func(*retryCompletionFixture) {}, true},
		{"failure", func(f *retryCompletionFixture) { f.parent.Phase = wf.NodeFailed }, true},
		{"prior-skip-later-cycle", func(f *retryCompletionFixture) {
			f.opened.Status, f.opened.NeverRunSkip = stepmodel.StepSkipped, true
			f.attempts["gen"], f.attempts["gen-0"] = upstreamAttempt{Attempt: 3, Cycle: 2}, upstreamAttempt{Attempt: 3, Cycle: 2}
		}, true},
		{"unused-outer-retry-branch", func(f *retryCompletionFixture) { f.opened.Path, f.opened.Order = "gen.compile", []int{1, 0} }, true},
		{"outer-branch-still-exists", func(f *retryCompletionFixture) { f.opened.Path, f.opened.Order = "gen.compile", []int{0, 1} }, false},
		{"missing-child-still-listed", func(f *retryCompletionFixture) { f.parent.Children = []string{"gen-1"} }, false},
		{"parent-running", func(f *retryCompletionFixture) { f.parent.Phase = wf.NodeRunning }, false},
		{"parent-missing", func(f *retryCompletionFixture) { f.parent.ID = "" }, false},
		{"unopened-parent-running", func(f *retryCompletionFixture) { f.opened = f.old; f.parent.Phase = wf.NodeRunning }, false},
		{"child-still-listed", func(f *retryCompletionFixture) { f.parent.Children = append(f.parent.Children, "gen-1") }, false},
		{"other-path", func(f *retryCompletionFixture) { f.parent.Name = "pipeline.other" }, false},
		{"other-retry-depth", func(f *retryCompletionFixture) { f.opened.Order = []int{0, 1} }, false},
		{"unmarked-parent", func(f *retryCompletionFixture) { delete(f.attempts, "gen") }, false},
		{"stale-parent-cycle", func(f *retryCompletionFixture) { f.attempts["gen"] = upstreamAttempt{Attempt: 2, Cycle: 2} }, false},
		{"unmarked-child", func(f *retryCompletionFixture) { delete(f.attempts, "gen-1") }, false},
		{"stale-child-attempt", func(f *retryCompletionFixture) { f.attempts["gen-1"] = upstreamAttempt{Attempt: 2, Cycle: 1} }, false},
		{"no-history", func(f *retryCompletionFixture) { f.opened.History = nil }, false},
		{"ordinary-child", func(f *retryCompletionFixture) { f.opened.RestartCycle = 0 }, false},
		{"started-child", func(f *retryCompletionFixture) {
			f.opened.StartedAt = new(time.Unix(205, 0))
			f.opened.Status = stepmodel.StepRunning
		}, false},
		{"pod-child", func(f *retryCompletionFixture) { f.opened.PodUID = "executed" }, false},
		{"exit-child", func(f *retryCompletionFixture) { f.opened.Exit = new(7) }, false},
		{"offloaded", func(f *retryCompletionFixture) { f.w.Status.OffloadNodeStatusVersion = "unavailable" }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newRetryCompletionFixture()
			test.change(&f)
			checkRetryCompletionProof(t, f, test.complete)
		})
	}
}

func checkRetryCompletionProof(t *testing.T, f retryCompletionFixture, complete bool) {
	t.Helper()
	f.w.Status.Nodes["gen"] = f.parent
	if f.parent.ID == "" {
		delete(f.w.Status.Nodes, "gen")
	}
	if err := saveUpstreamAttempts(f.w, f.attempts); err != nil {
		t.Fatal(err)
	}
	observed, err := Project(t.Context(), Projection{Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "gen", Name: "gen"}}}, Workflow: f.w, PreviousNodes: []stateport.Node{f.opened}})
	if err != nil {
		t.Fatal(err)
	}
	if observed.Complete != complete {
		t.Fatalf("complete=%v want=%v", observed.Complete, complete)
	}
	history := f.opened.History
	if f.opened.Attempt == f.old.Attempt {
		history = []stateport.Node{f.old}
	}
	for _, n := range observed.Nodes {
		if n.NodeID == f.opened.NodeID {
			if n.NeverRunSkip != complete || (n.Status == stepmodel.StepSkipped) != complete || !stateport.SameNodeHistory(n.History, history) {
				t.Fatal("skip or history lacks authoritative proof", n)
			}
		}
	}
}
