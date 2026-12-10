package argojob

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func upstreamGraph() (*wf.Workflow, admissioncontract.Plan, model.LiveHold) {
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "pipeline", UID: "native", ResourceVersion: "1"}, Spec: wf.WorkflowSpec{Entrypoint: "pipeline", Templates: []wf.Template{{Name: "pipeline", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "setup", Template: "leaf"}, {Name: "gen", Template: "leaf", Dependencies: []string{"setup"}}, {Name: "build", Template: "leaf", Dependencies: []string{"gen"}}, {Name: "test", Template: "leaf", Dependencies: []string{"build"}}, {Name: "other", Template: "leaf", Dependencies: []string{"setup"}}}}}, {Name: "leaf"}}}, Status: wf.WorkflowStatus{Phase: wf.WorkflowRunning, StartedAt: meta.NewTime(time.Unix(100, 0)), Nodes: wf.Nodes{
		"pipeline": {ID: "pipeline", Name: "pipeline", TemplateName: "pipeline", Type: wf.NodeTypeDAG, Phase: wf.NodeRunning, Children: []string{"setup"}, StartedAt: meta.NewTime(time.Unix(100, 0))},
		"setup":    {ID: "setup", Name: "pipeline.setup", TemplateName: "leaf", BoundaryID: "pipeline", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded, Children: []string{"gen", "other"}},
		"gen":      {ID: "gen", Name: "pipeline.gen", TemplateName: "leaf", BoundaryID: "pipeline", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded, Children: []string{"build"}},
		"build":    {ID: "build", Name: "pipeline.build", TemplateName: "leaf", BoundaryID: "pipeline", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded, Children: []string{"test"}},
		"test":     {ID: "test", Name: "pipeline.test", TemplateName: "leaf", BoundaryID: "pipeline", Type: wf.NodeTypePod, Phase: wf.NodeRunning},
		"other":    {ID: "other", Name: "pipeline.other", TemplateName: "leaf", BoundaryID: "pipeline", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded},
	}}}
	plan := admissioncontract.Plan{Exact: true}
	for _, name := range []string{"setup", "gen", "build", "test", "other"} {
		plan.Entries = append(plan.Entries, admissioncontract.PlanEntry{Path: name, Name: name, HoldArmed: true, HoldEligible: true})
	}
	return w, plan, model.LiveHold{HeldNotice: model.HeldNotice{Step: "test", NodeID: "test"}}
}

func TestResumeFromStepNativeResetSet(t *testing.T) {
	w, plan, h := upstreamGraph()
	before := w.DeepCopy()
	out, pods, err := planFromStep(t.Context(), w, fromStepInput{plan, h, "gen"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"gen", "build", "test"} {
		if _, kept := out.Status.Nodes[name]; kept {
			t.Fatal("dependent kept stale output", name, out.Status.Nodes)
		}
	}
	for _, name := range []string{"setup", "other"} {
		if out.Status.Nodes[name].Phase != wf.NodeSucceeded {
			t.Fatal("unrelated pass reset", name)
		}
	}
	if len(pods) != 3 || out.UID != w.UID || out.Name != w.Name || !out.Status.StartedAt.Equal(&w.Status.StartedAt) {
		t.Fatal("retry changed run or deadline", pods, out)
	}
	if !reflect.DeepEqual(w, before) {
		t.Fatal("planner mutated the live snapshot")
	}
}

func TestResumeFromStepRefusals(t *testing.T) {
	for _, scenario := range []string{"missing", "same", "unrelated", "unarmed", "ineligible", "dynamic", "secret", "credential", "not exact", "suspended", "active sibling", "outputs", "result", "no native node"} {
		t.Run(scenario, func(t *testing.T) {
			w, plan, h := upstreamGraph()
			from := mutateUpstreamPlan(scenario, w, &plan)

			out, pods, err := planFromStep(t.Context(), w, fromStepInput{plan, h, from})
			if err == nil || out != nil || len(pods) != 0 {
				t.Fatal("unsafe retry planned", out, pods, err)
			}
			reason := publicerr.Classify(err).Reason()
			if len([]rune(reason)) > 40 || strings.TrimSpace(reason) == "" {
				t.Fatal("unbounded reason", reason)
			}
		})
	}
}

func mutateUpstreamPlan(scenario string, w *wf.Workflow, plan *admissioncontract.Plan) string {
	mutateUpstreamEntry(scenario, plan)
	switch scenario {
	case "suspended":
		w.Spec.Suspend = new(true)
	case "active sibling":
		n := w.Status.Nodes["other"]
		n.Phase = wf.NodeRunning
		w.Status.Nodes[n.ID] = n
	case "no native node":
		delete(w.Status.Nodes, "gen")
	}
	if from, ok := map[string]string{"missing": "missing", "same": "test", "unrelated": "other"}[scenario]; ok {
		return from
	}
	return "gen"
}

func mutateUpstreamEntry(scenario string, plan *admissioncontract.Plan) {
	switch scenario {
	case "unarmed":
		plan.Entries[1].HoldArmed = false
	case "ineligible":
		plan.Entries[1].HoldEligible = false
	case "dynamic":
		plan.Entries[1].Dynamic = true
	case "secret":
		plan.Entries[0].SecretRoute = true
	case "credential":
		plan.Entries[0].CredentialIntent = true
	case "not exact":
		plan.Exact = false
	case "outputs":
		plan.Entries[1].OutputParameters = true
	case "result":
		plan.Entries[1].ResultConsumed = true
	}
}

func TestResumeFromStepNativeRetryProducer(t *testing.T) {
	w, plan, h := upstreamGraph()
	producer := w.Status.Nodes["gen"]
	producer.Type = wf.NodeTypeRetry
	producer.Children = []string{"gen-0", "gen-1"}
	w.Status.Nodes["gen"] = producer
	for i, phase := range []wf.NodePhase{wf.NodeFailed, wf.NodeSucceeded} {
		id := fmt.Sprintf("gen-%d", i)
		n := wf.NodeStatus{ID: id, Name: fmt.Sprintf("pipeline.gen(%d)", i), TemplateName: "leaf", Type: wf.NodeTypePod, Phase: phase, BoundaryID: "pipeline", NodeFlag: &wf.NodeFlag{Retried: true}}
		if i == 1 {
			n.Children = []string{"build"}
		}
		w.Status.Nodes[id] = n
	}
	out, _, err := planFromStep(t.Context(), w, fromStepInput{plan, h, "gen"})
	if err != nil {
		t.Fatal("successful retried producer refused", err)
	}
	for _, id := range []string{"gen", "gen-0", "gen-1", "build", "test"} {
		if _, kept := out.Status.Nodes[id]; kept {
			t.Fatal("native retry kept a producer attempt", id)
		}
	}
}

func TestResumeFromStepNativeStepsTemplate(t *testing.T) {
	w, plan, h := upstreamGraph()
	w.Spec.Templates[0].DAG = nil
	groups := [][]string{{"setup", "other"}, {"gen"}, {"build"}, {"test"}}
	for i, names := range groups {
		id := fmt.Sprintf("group-%d", i)
		phase := wf.NodeSucceeded
		if i == 3 {
			phase = wf.NodeRunning
		}
		w.Status.Nodes[id] = wf.NodeStatus{ID: id, Name: fmt.Sprintf("pipeline[%d]", i), Type: wf.NodeTypeStepGroup, Phase: phase, BoundaryID: "pipeline", Children: names}
		group := wf.ParallelSteps{}
		for _, name := range names {
			group.Steps = append(group.Steps, wf.WorkflowStep{Name: name, Template: "leaf"})
			n := w.Status.Nodes[name]
			n.Name = fmt.Sprintf("pipeline[%d].%s", i, name)
			n.Children = nil
			if i < 3 {
				n.Children = []string{fmt.Sprintf("group-%d", i+1)}
			}
			w.Status.Nodes[name] = n
		}
		w.Spec.Templates[0].Steps = append(w.Spec.Templates[0].Steps, group)
	}
	for j := range plan.Entries {
		plan.Entries[j].Path = nodePath(w, w.Status.Nodes[plan.Entries[j].Name])
	}
	root := w.Status.Nodes[w.Name]
	root.Type = wf.NodeTypeSteps
	root.Children = []string{"group-0"}
	w.Status.Nodes[root.ID] = root
	h.Step = "[3].test"
	out, _, err := planFromStep(t.Context(), w, fromStepInput{plan, h, "[1].gen"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"gen", "build", "test"} {
		if _, kept := out.Status.Nodes[id]; kept {
			t.Fatal("steps retry retained stale dependent", id)
		}
	}
	if out.Status.Nodes["setup"].Phase != wf.NodeSucceeded || out.Status.Nodes["other"].Phase != wf.NodeSucceeded {
		t.Fatal("steps retry reset earlier passes")
	}
}
