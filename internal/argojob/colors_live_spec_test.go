package argojob_test

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
)

// These fixtures are the Colors pipeline at 27126f630cec and the spec of
// production run 008b1a157cff (v0.30.24), before any assist action.
// Node hostnames are neutralized; the spec includes current helper receipt outputs.
func colorsAdmission(t *testing.T) (*admissioncontract.PreparedAdmission, *wf.Workflow) {
	t.Helper()
	document, err := os.ReadFile("testdata/colors-build.yaml")
	compositionOK(t, err)
	raw, err := os.ReadFile("testdata/colors-live-workflow.json")
	compositionOK(t, err)
	live := &wf.Workflow{}
	compositionOK(t, json.Unmarshal(raw, live))
	// This recorded branch run predates the empty schedule parameter.
	live.Spec.Arguments.Parameters = slices.Insert(live.Spec.Arguments.Parameters, 0, wf.Parameter{Name: "oberth-schedule", Value: wf.AnyStringPtr("")})
	// The captured helper spec predates the notice setting; keep its other fields.
	for i := range live.Spec.Templates {
		template := &live.Spec.Templates[i]
		main := template.Container
		if template.Script != nil {
			main = &template.Script.Container
		}
		if main == nil {
			continue
		}
		index := slices.IndexFunc(main.Env, func(v core.EnvVar) bool { return v.Name == "OBERTH_HOLD_TTL" })
		if index >= 0 {
			main.Env = slices.Insert(main.Env, index, core.EnvVar{Name: "OBERTH_HOLD_NOTICE_TTL", Value: "300"})
		}
	}
	// The installed defaults include installer.defaultRunPriority in addition
	// to the chart retention defaults.
	defaults := renderedWorkflowDefaults(t)
	var base wf.Workflow
	compositionOK(t, json.Unmarshal(defaults.WorkflowDefaults, &base))
	base.Spec.Priority = new(int32(0))
	base.Spec.PodPriorityClassName = "oberth-run-oberth-lint"
	defaults.WorkflowDefaults, err = sourcecontract.CanonicalJSON(base)
	compositionOK(t, err)
	defaults.Digest = sourcecontract.Digest(defaults.WorkflowDefaults)
	const repository = "github/oberthci/oberth-colors"
	const sha = "27126f630cec04e8ac66206000abee1ace2278de"
	pipeline, err := identityname.Name(identityname.Key{Repository: repository}, identityname.PipelineCI)
	compositionOK(t, err)
	r := admissioncontract.PrepareRequest{
		Mode: admissioncontract.ModeSubmit, Repository: repository, RunID: "008b1a157cffe09bbb4debb40e03f398",
		Ref: "refs/heads/feature/teal-colour", ObjectSHA: sha, CommitSHA: sha, Trigger: model.TriggerBranch,
		SelectedFile: ".oberth/build.yaml", FileBlob: strings.Repeat("b", 40), Document: document,
		Defaults: defaults, IdentityRequest: admissioncontract.IdentityRequest{Namespace: "oberth-runs", PipelineAccount: pipeline},
	}
	r.SourceReceipt = sourcecontract.Receipt{Version: 1, Revision: sourcecontract.Revision{Repository: repository, Commit: sha}, ObjectSHA: sha, File: r.SelectedFile, Blob: r.FileBlob, DocumentDigest: sourcecontract.Digest(document)}
	e := newTestExecutor(t, argojob.Config{CheckReference: installedFixtureClass, Accounts: fake.Accounts{Names: map[string]string{pipeline: "pipeline-uid"}}})
	hooks := e.Hooks(nativebinding.Preparation{Repository: repository, File: r.SelectedFile, Assist: true, HoldTTL: 1200 * time.Second, HelperImage: live.Spec.Templates[1].InitContainers[0].Image})
	hooks.BindSource = func(_ context.Context, d sourcecontract.Descriptor) (sourcecontract.Binding, error) {
		return sourcecontract.Binding{Descriptor: d, RepositoryID: 32, Revision: r.SourceReceipt.Revision, Export: sourcecontract.Export{Ref: sourcecontract.Ref{Name: r.Ref, ObjectSHA: sha, CommitSHA: sha}, DefaultBranch: sourcecontract.Ref{Name: "refs/heads/main", ObjectSHA: sha, CommitSHA: sha}}}, nil
	}
	p, err := argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{ServerNamespace: "oberth", ArgoNamespace: "oberth-runs", SecretstoreAddress: "https://oberth-store.oberth.svc:8200"}, hooks)
	compositionOK(t, err)
	return p, live
}

func TestColorsLiveSpecAfterSubmission(t *testing.T) {
	p, live := colorsAdmission(t)
	f := &fake.Workflows{}
	e := newTestExecutor(t, argojob.Config{Workflows: f, Runs: memoryAdmission(t, p)})
	binding, err := e.Create(t.Context(), p)
	compositionOK(t, err)
	want := f.Object.Spec
	// Admission already applies collection policy. Submission adds metadata,
	// never a spec change; the native controller resolves non-template globals.
	if !reflect.DeepEqual(want, p.View().Workflow.Spec) {
		t.Fatal("submission changed the sealed spec")
	}
	checkColorsSpecDifference(t, want, live)
	// Use the captured native Steps state and the actual submitted identity;
	// collection releases the record finalizer and the Pods may already be gone.
	live.ObjectMeta = f.Object.ObjectMeta
	live.Finalizers = slices.DeleteFunc(live.Finalizers, func(f string) bool { return f == nativebinding.RecordFinalizer })
	in := argojob.ResumeInput{Predecessor: binding, Sealed: p.View(), Workflow: live, RunID: "run-0000000000000002", Commit: strings.Repeat("f", 40), Now: live.Status.FinishedAt.Add(time.Minute)}
	before := live.DeepCopy()
	plan, err := argojob.PlanResume(t.Context(), in)
	compositionOK(t, err)
	if !slices.Equal(plan.Carried, []string{"[0].format", "[1].vet"}) || !slices.Contains(plan.Remaining, "[2].unit") || len(plan.Remaining) != 5 {
		t.Fatal("Colors retry did not retain passed steps and retry unit onward", plan.Carried, plan.Remaining)
	}
	if !reflect.DeepEqual(before, live) || !jsonEqual(t, p.View().Workflow.Spec, want) {
		t.Fatal("comparison or retry mutated its inputs")
	}
	for _, test := range []struct {
		name, field string
		change      func(*wf.WorkflowSpec)
	}{
		{"default env", "spec.templateDefaults.container.env[5].value", func(s *wf.WorkflowSpec) { s.TemplateDefaults.Container.Env[5].Value = "tampered" }},
		{"schedule", "spec.arguments.parameters[0].value", func(s *wf.WorkflowSpec) { s.Arguments.Parameters[0].Value = wf.AnyStringPtr("nightly") }},
		{"argument", "spec.arguments.parameters[3].value", func(s *wf.WorkflowSpec) { s.Arguments.Parameters[3].Value = wf.AnyStringPtr("tampered") }},
		{"image", "spec.templates[1].container.image", func(s *wf.WorkflowSpec) { s.Templates[1].Container.Image = "other:1" }},
		{"source", "spec.templates[1].inputs.artifacts[0].plugin.key", func(s *wf.WorkflowSpec) { s.Templates[1].Inputs.Artifacts[0].Plugin.Key = "other" }},
		{"pod patch", "spec.podSpecPatch", func(s *wf.WorkflowSpec) { s.PodSpecPatch = "{}" }},
		{"priority", "spec.priority", func(s *wf.WorkflowSpec) { s.Priority = new(int32(1)) }},
		{"ttl", "spec.ttlStrategy.secondsAfterCompletion", func(s *wf.WorkflowSpec) { s.TTLStrategy.SecondsAfterCompletion = new(int32(7200)) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			changed := in
			changed.Workflow = live.DeepCopy()
			test.change(&changed.Workflow.Spec)
			_, err := argojob.PlanResume(t.Context(), changed)
			if err == nil || refusalReason(t, err) != argojob.ReasonResumeChanged || publicerr.Classify(err).Detail != "live spec differs: "+test.field {
				t.Fatal("changed Colors pipeline was not refused with its field", err)
			}
		})
	}
}

func checkColorsSpecDifference(t *testing.T, want wf.WorkflowSpec, live *wf.Workflow) {
	t.Helper()
	if want.TemplateDefaults.Container.Env[5].Value != "{{workflow.parameters.oberth-trigger}}" || live.Spec.TemplateDefaults.Container.Env[5].Value != "branch" {
		t.Fatal("fixture no longer reproduces the controller substitution")
	}
	unchanged := live.DeepCopy()
	unchanged.Spec.TemplateDefaults.Container.Env[5].Value = want.TemplateDefaults.Container.Env[5].Value
	if !jsonEqual(t, want, unchanged.Spec) {
		t.Fatal("unexpected differences beyond spec.templateDefaults.container.env[5].value")
	}
	t.Log("only spec.templateDefaults.container.env[5].value differs: {{workflow.parameters.oberth-trigger}} -> branch")
}
