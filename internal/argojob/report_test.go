package argojob_test

import (
	"fmt"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func reportNode(id, path, value string) wf.NodeStatus {
	n := nativeNode(id, path, wf.NodeSucceeded, 2)
	n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "other", Value: wf.AnyStringPtr("private")}, {Name: "journey", Value: wf.AnyStringPtr(value)}}}
	return n
}

func TestReportFollowsLatestAttempt(t *testing.T) {
	w := nativeWorkflow()
	first := reportNode("one", ".build(0)", "old")
	first.Phase = wf.NodeFailed
	second := reportNode("two", ".build(1)", "new\nresult")
	w.Status.Nodes = wf.Nodes{"retry": {ID: "retry", Name: w.Name + ".build", Type: wf.NodeTypeRetry, Children: []string{"one", "two"}}, "one": first, "two": second}
	in := argojob.Projection{Plan: admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "build", Name: "build"}}}, Workflow: w}
	if got := project(t, in).Steps[0].Report; got != nil {
		t.Fatal("unrequested output captured", got)
	}
	in.Plan.Entries[0].ReportParameter = "journey"
	out := project(t, in)
	got := out.Steps[0].Report
	if got == nil || got.Parameter != "journey" || got.Value != "new\nresult" || got.Reason != "" {
		t.Fatal(got)
	}
	old := out.Steps[0].Clone()
	old.Report.Value = "other"
	if got.Value == old.Report.Value || stateport.EqualStepFacts(out.Steps, []stepmodel.RunStep{old}) {
		t.Fatal("report aliased or ignored")
	}
	in.Previous, in.PreviousNodes = out.Steps, out.Nodes
	second.Outputs = nil
	w.Status.Nodes["two"] = second
	if retained := project(t, in).Steps[0].Report; retained == nil || *retained != *got {
		t.Fatal("late snapshot lost report", retained)
	}
}

func TestReportLimitsKeepWholeValues(t *testing.T) {
	w := nativeWorkflow()
	in := argojob.Projection{Workflow: w}
	for i, length := range []int{65537, 65536, 65536, 65536, 65536, 1} {
		id := fmt.Sprintf("job%d", i)
		w.Status.Nodes[id] = reportNode(id, "."+id, strings.Repeat("x", length))
		in.Plan.Entries = append(in.Plan.Entries, admissioncontract.PlanEntry{Path: id, Name: id, ReportParameter: "journey"})
	}
	out := project(t, in)
	for i, step := range out.Steps {
		r := step.Report
		if r == nil {
			t.Fatal("missing report", i)
		}
		if i == 0 || i == 5 {
			if r.Value != "" || r.Reason == "" {
				t.Fatal("partial report", i)
			}
		} else if len(r.Value) != 65536 || r.Reason != "" {
			t.Fatal("unexpected refusal", i)
		}
	}
}
