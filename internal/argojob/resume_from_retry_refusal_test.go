package argojob_test

import (
	"encoding/json"
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestResumeFromStepRetryScopePreflight(t *testing.T) {
	for _, placement := range []string{"leaf", "ancestor", "subtree", "declared-leaf", "uncreated-subtree", "uncreated-steps", "library-subtree", "library-without-native-cache", "plain-library-without-native-cache", "uncreated-hook", "workflow-default", "workflow-global"} {
		t.Run(placement, func(t *testing.T) {
			f := upstreamRetryScopeFixture(t, placement)
			w := f.config.Workflows.(*fake.Workflows).Object
			owner := f.config.Runs.(*statefake.Runs)

			before := w.DeepCopy()
			nodes, err := owner.Nodes(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			err = newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
			if placement == "plain-library-without-native-cache" {
				if err != nil || f.writes != 1 || f.pods.Deletes != 1 {
					t.Fatal("retry-free sealed library changed", err, f.writes, f.pods.Deletes)
				}
				return
			}
			if err == nil || publicerr.Classify(err).Reason() != "rerun from step: retry in reset scope" {
				t.Fatal("retry scope escaped precise preflight refusal", err)
			}
			checkRetryScopeUnchanged(t, f, before, nodes)
		})
	}
}

func checkRetryScopeUnchanged(t *testing.T, f *liveResumeFixture, before *wf.Workflow, nodes []stateport.Node) {
	t.Helper()
	owner := f.config.Runs.(*statefake.Runs)
	w := f.config.Workflows.(*fake.Workflows).Object
	after, readErr := owner.Nodes(t.Context(), f.request.Binding.RunID)
	compositionOK(t, readErr)
	if f.writes != 0 || f.dispatches != 0 || f.pods.Deletes != 0 || !reflect.DeepEqual(before, w) || !reflect.DeepEqual(nodes, after) {
		t.Fatal("refusal reserved, captured or mutated", f.writes, f.dispatches, f.pods.Deletes)
	}
}

func upstreamRetryScopeFixture(t *testing.T, placement string) *liveResumeFixture {
	t.Helper()
	f := upstreamResumeFixture(t)
	w := f.config.Workflows.(*fake.Workflows).Object
	if placement == "library-without-native-cache" || placement == "plain-library-without-native-cache" {
		placeUpstreamRetry(f, "library-subtree")
	} else {
		placeUpstreamRetry(f, placement)
	}
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	view := r.Admission.Clone()
	view.Workflow.Spec = w.Spec
	if placement == "library-without-native-cache" || placement == "plain-library-without-native-cache" {
		spec := wf.WorkflowSpec{Templates: []wf.Template{w.Status.StoredTemplates["namespaced/library/main"], w.Status.StoredTemplates["namespaced/library/retry-leaf"]}}
		if placement == "plain-library-without-native-cache" {
			spec.Templates[1].RetryStrategy = nil
		}
		raw, err := json.Marshal(spec)
		compositionOK(t, err)
		view.Templates = []admissioncontract.TemplateSnapshot{{Namespace: w.Namespace, Name: "library", UID: "library-uid", ResourceVersion: "1", Spec: raw}}
		w.Status.StoredTemplates = nil
	}
	for i := range view.Plan.Entries {
		if view.Plan.Entries[i].Path == "gen" {
			view.Plan.Entries[i].Path = f.request.FromStep
		}
	}
	sealed, err := admissioncontract.Seal(view)
	compositionOK(t, err)
	r.Admission = sealed.View()
	owner.SeedRun(r)
	f.request.Binding.Identity, f.request.Binding.SpecSHA256 = r.Admission.Digest, r.Admission.SpecDigest
	w.Annotations[nativebinding.AdmissionAnnotation], w.Annotations[nativebinding.IdentityAnnotation] = r.Admission.Digest, r.Admission.SpecDigest
	observed, err := argojob.Project(t.Context(), argojob.Projection{Plan: r.Admission.Plan, Workflow: w})
	compositionOK(t, err)
	owner.SeedNodes(r.ID, observed.Nodes)
	return f
}

func placeUpstreamRetry(f *liveResumeFixture, placement string) {
	w := f.config.Workflows.(*fake.Workflows).Object
	switch placement {
	case "leaf", "subtree":
		key := "gen"
		if placement == "subtree" {
			key = "build"
		}
		parent := w.Status.Nodes[key]
		child := parent
		child.ID, child.Name = key+"-0", parent.Name+"(0)"
		parent.Type, parent.Children = wf.NodeTypeRetry, []string{child.ID}
		w.Status.Nodes[key], w.Status.Nodes[child.ID] = parent, child
	case "ancestor":
		gen := w.Status.Nodes["gen"]
		gen.Name = w.Name + ".outer(0).gen"
		w.Status.Nodes["gen"] = gen
		w.Status.Nodes["outer"] = wf.NodeStatus{ID: "outer", Name: w.Name + ".outer", Type: wf.NodeTypeRetry, Phase: wf.NodeRunning, Children: []string{"outer-0"}}
		w.Status.Nodes["outer-0"] = wf.NodeStatus{ID: "outer-0", Name: w.Name + ".outer(0)", Type: wf.NodeTypeDAG, Phase: wf.NodeRunning, Children: []string{"gen"}}
		n := w.Status.Nodes[w.Name]
		n.Children = []string{"outer"}
		w.Status.Nodes[w.Name] = n
		f.request.FromStep = "outer.gen"
	case "declared-leaf":
		upstreamTask(w, "gen").Inline.RetryStrategy = &wf.RetryStrategy{}
	case "uncreated-subtree", "uncreated-steps", "library-subtree":
		n := w.Status.Nodes["build"]
		n.TemplateName = "recreate"
		w.Status.Nodes["build"] = n
		w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "recreate", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "later", Inline: &wf.Template{RetryStrategy: &wf.RetryStrategy{}}}}}})
		if placement == "uncreated-steps" {
			w.Spec.Templates[len(w.Spec.Templates)-1] = wf.Template{Name: "recreate", Steps: []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "later", Template: "retry-leaf"}}}}}
			w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "retry-leaf", RetryStrategy: &wf.RetryStrategy{}})
		}
		if placement == "library-subtree" {
			w.Spec.Templates[len(w.Spec.Templates)-1] = wf.Template{Name: "recreate", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "library", TemplateRef: &wf.TemplateRef{Name: "library", Template: "main"}}}}}
			w.Status.StoredTemplates = map[string]wf.Template{
				"namespaced/library/main":       {Name: "main", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "child", Template: "retry-leaf"}}}},
				"namespaced/library/retry-leaf": {Name: "retry-leaf", RetryStrategy: &wf.RetryStrategy{}},
			}
		}
	case "uncreated-hook":
		w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "retry-hook", RetryStrategy: &wf.RetryStrategy{}})
		upstreamTask(w, "gen").OnExit = "retry-hook"
	case "workflow-global":
		w.Spec.RetryStrategy = &wf.RetryStrategy{}
	case "workflow-default":
		w.Spec.TemplateDefaults = &wf.Template{RetryStrategy: &wf.RetryStrategy{}}
	}
}

func upstreamTask(w *wf.Workflow, name string) *wf.DAGTask {
	for i := range w.Spec.Templates[0].DAG.Tasks {
		if w.Spec.Templates[0].DAG.Tasks[i].Name == name {
			return &w.Spec.Templates[0].DAG.Tasks[i]
		}
	}
	panic("fixture task missing")
}

func TestResumeFromStepPausedContinuationRefusesPatch(t *testing.T) {
	f := upstreamResumeFixture(t)
	p := &interruptedUpstreamPods{Pods: f.pods, fail: true}
	f.config.Pods = p
	if err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request); err == nil {
		t.Fatal("expected interrupted cleanup")
	}
	w := f.config.Workflows.(*fake.Workflows).Object
	before := w.DeepCopy()
	nodes, err := f.config.Progress.Nodes(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	// The patch-only branch supplies this field after stacking; keep the boundary pin here.
	compositionOK(t, json.Unmarshal([]byte(`{"Patch":"changed revision"}`), &f.request))
	p.fail = false
	_, found, err := newTestExecutor(t, f.config).ContinueHoldResume(t.Context(), f.request)
	if !found || err == nil || publicerr.Classify(err).Reason() != "paused rerun cannot change patch" {
		t.Fatal("changed patch continued sealed operation", found, err)
	}
	after, readErr := f.config.Progress.Nodes(t.Context(), f.request.Binding.RunID)
	compositionOK(t, readErr)
	if f.pods.Deletes != 0 || f.writes != 1 || !reflect.DeepEqual(before, w) || !reflect.DeepEqual(nodes, after) {
		t.Fatal("patch refusal changed accepted operation")
	}
}
