package argojob_test

import (
	"encoding/json"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
)

func TestScheduleOutcomeFollowsFinalAttempt(t *testing.T) {
	w := nativeWorkflow()
	first := reportNode("one", ".build(0)", "skipped")
	first.Phase = wf.NodeFailed
	second := reportNode("two", ".build(1)", "ran")
	w.Status.Nodes = wf.Nodes{"retry": {ID: "retry", Name: w.Name + ".build", Type: wf.NodeTypeRetry, Children: []string{"one", "two"}}, "one": first, "two": second}
	in := argojob.Projection{Plan: admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "build", Name: "build"}}}, Workflow: w}
	in.Plan.Notify = model.ScheduleNotify{Step: "build", Parameter: "journey"}
	for _, value := range []string{"ran", "skipped", "unsafe untrusted text"} {
		second = reportNode("two", ".build(1)", value)
		w.Status.Nodes["two"] = second
		out := project(t, in)
		step := out.Steps[0]
		raw, err := json.Marshal(step)
		if err != nil || strings.Contains(string(raw), "unsafe") || step.Report != nil {
			t.Fatal("output leaked")
		}
		if value != "unsafe untrusted text" && !strings.Contains(string(raw), `"schedule_outcome":"`+value+`"`) {
			t.Fatalf("missing typed %s", value)
		}
		in.Previous, in.PreviousNodes = out.Steps, out.Nodes
		second.Outputs = nil
		w.Status.Nodes["two"] = second
		late := project(t, in).Steps[0]
		if late.ScheduleOutcome != step.ScheduleOutcome {
			t.Fatal("same attempt lost evidence")
		}
		in.Previous, in.PreviousNodes = nil, nil
	}
}
