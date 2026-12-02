package argoworkflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestNestedDefaultsKeepReferencesDormant(t *testing.T) {
	t.Parallel()
	for _, shape := range []string{"steps", "DAG"} {
		t.Run(shape, func(t *testing.T) {
			w := simpleWorkflow()
			w.Spec.TemplateDefaults, _ = nestedSynchronizationDefault(shape, nil)
			ref := &wfv1.TemplateRef{Name: "dormant", Template: "work"}
			if shape == "steps" {
				group := &w.Spec.TemplateDefaults.Steps[0]
				group.Steps = append(group.Steps, wfv1.WorkflowStep{Name: "dormant", TemplateRef: ref})
			} else {
				dag := w.Spec.TemplateDefaults.DAG
				dag.Tasks = append(dag.Tasks, wfv1.DAGTask{Name: "dormant", TemplateRef: ref})
			}
			reads := 0
			p := Policy{TemplateGetter: func(_ context.Context, name string) (*wfv1.WorkflowTemplate, error) {
				reads++
				return sharedObject(name), nil
			}}
			prepared, err := Prepare(t.Context(), requestFor(t, w), p, identityHooks())
			if err != nil || prepared == nil || reads != 0 {
				t.Fatal("raw defaults must not resolve dormant references", reads, err)
			}
		})
	}
}

func TestNestedDefaultsShareInspectionBudget(t *testing.T) {
	t.Parallel()
	for _, operations := range []int{maxInspectionNodes, maxInspectionNodes + 1} {
		w := simpleWorkflow()
		tasks := make([]wfv1.DAGTask, operations-2)
		for i := range tasks {
			tasks[i] = wfv1.DAGTask{Name: fmt.Sprintf("dormant-%d", i), Template: "main"}
		}
		w.Spec.TemplateDefaults = &wfv1.Template{DAG: &wfv1.DAGTemplate{Tasks: tasks}}
		// One named template and its entrypoint precede inspection of raw defaults.
		err := (Policy{}).admit(t.Context(), w, admissioncontract.PrepareRequest{}, identityHooks())
		assertBoundary(t, err, operations == maxInspectionNodes)
		if operations > maxInspectionNodes {
			requireCode(t, err, "inspection")
		}
	}
}

func nestedDefaultCarriers() []mutexCarrier {
	var carriers []mutexCarrier
	for _, origin := range []string{"local", "shared", "workflow defaults"} {
		for _, shape := range []string{"steps", "DAG", "steps/DAG", "DAG/steps"} {
			_, suffix := nestedSynchronizationDefault(shape, nil)
			path := "spec.templateDefaults" + suffix
			if origin == "shared" {
				path = "templates[shared]." + path
			}
			carriers = append(carriers, mutexCarrier{"nested defaults " + origin + "/" + shape, path,
				func(t *testing.T, d *checkDocument, s *wfv1.Synchronization) {
					defaults, _ := nestedSynchronizationDefault(shape, s)
					switch origin {
					case "local":
						d.wf.Spec.TemplateDefaults = defaults
					case "shared":
						obj := sharedObject("shared")
						obj.Spec.TemplateDefaults = defaults
						d.wf = sharedConsumer("shared", "work")
						d.policy.TemplateGetter = getterFor(map[string]*wfv1.WorkflowTemplate{"shared": obj})
					case "workflow defaults":
						raw, err := json.Marshal(&wfv1.Workflow{Spec: wfv1.WorkflowSpec{TemplateDefaults: defaults}})
						if err != nil {
							t.Fatal(err)
						}
						canonical, err := sourcecontract.CanonicalJSON(json.RawMessage(raw))
						if err != nil {
							t.Fatal(err)
						}
						d.request.Defaults.WorkflowDefaults = raw
						d.request.Defaults.Digest = sourcecontract.Digest(canonical)
					}
				}})
		}
	}
	return carriers
}

func nestedSynchronizationDefault(shape string, s *wfv1.Synchronization) (*wfv1.Template, string) {
	leaf := simpleWorkflow().Spec.Templates[0].DeepCopy()
	leaf.Synchronization = s
	path := ""
	parts := strings.Split(shape, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] == "steps" {
			leaf = &wfv1.Template{Steps: []wfv1.ParallelSteps{{Steps: []wfv1.WorkflowStep{{Name: "child", Inline: leaf}}}}}
			path = `.steps[0]["child"].inline` + path
		} else {
			leaf = &wfv1.Template{DAG: &wfv1.DAGTemplate{Tasks: []wfv1.DAGTask{{Name: "child", Inline: leaf}}}}
			path = ".dag.tasks[child].inline" + path
		}
	}
	return leaf, path
}
