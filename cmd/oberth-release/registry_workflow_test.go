package main

import (
	"context"
	"errors"
	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"slices"
	"testing"
)

func TestReleasePushPrecedesPublication(t *testing.T) {
	w, err := argoworkflow.Decode(ownWorkflow(t, "release"))
	if err != nil {
		t.Fatal(err)
	}
	dependencies := map[string]string{}
	for _, task := range w.GetTemplateByName("release").DAG.Tasks {
		dependencies[task.Name] = task.Depends
	}
	if dependencies["release-images-pushed"] != "release-files-signed" || dependencies["release-published-immutable"] != "release-images-pushed" {
		t.Fatal("publication can run before signed images are pushed", dependencies)
	}
}

func TestReleaseSigningAndRegistryGrantsStaySeparate(t *testing.T) {
	r := ownRequest(ownWorkflow(t, "release"), "release", model.TriggerTag)
	r.Grants = releaseGrants(r)
	policy := ownPolicy()
	policy.Release = true
	hooks := ownHooks(t, r)
	called := false
	hooks.TransformNative = func(_ context.Context, _ *wfv1.Workflow, input admissioncontract.TransformInput) error {
		called = true
		if len(input.SecretGrants) != 4 {
			t.Fatal("secret delivery reached another step", input.SecretGrants)
		}
		for step, path := range map[string]string{"release-files-signed": "oberth/data/release/signing", "release-images-pushed": "oberth/data/release/registry-key",
			"release-published-immutable": "oberth/data/release/github-token", "latest-advanced-monotonic": "oberth/data/release/github-token"} {
			grants := input.SecretGrants[step]
			if len(grants) != 1 || grants[0].Step != step || grants[0].Path != path {
				t.Fatal("secret delivery crossed step grants", step, grants)
			}
		}
		return nil
	}
	if _, err := argoworkflow.Prepare(t.Context(), r, policy, hooks); err != nil || !called {
		t.Fatal("release grant preparation failed", err)
	}
}

// The separation holds because each step declares its own path: a crossed
// grant is not delivered, and a missing one names its own step and path.
func TestReleaseRegistryLoginIsDeclaredByThePushStepOnly(t *testing.T) {
	r := ownRequest(ownWorkflow(t, "release"), "release", model.TriggerTag)
	r.Grants = releaseGrants(r)
	policy := ownPolicy()
	policy.Release = true
	crossed := r.Clone()
	login := crossed.Grants[1]
	login.Step = "release-files-signed"
	crossed.Grants = append(crossed.Grants, login)
	hooks := ownHooks(t, crossed)
	hooks.TransformNative = func(_ context.Context, _ *wfv1.Workflow, input admissioncontract.TransformInput) error {
		if signing := input.SecretGrants["release-files-signed"]; len(signing) != 1 || signing[0].Path != "oberth/data/release/signing" {
			t.Fatal("the signing step was given the registry login", signing)
		}
		return nil
	}
	if _, err := argoworkflow.Prepare(t.Context(), crossed, policy, hooks); err != nil {
		t.Fatal("an unused grant refused the release", err)
	}
	missing := r.Clone()
	missing.Grants = slices.Delete(slices.Clone(missing.Grants), 1, 2)
	want := "oberth secret put --repo '" + r.Repository + "' --file '.oberth/release.yaml' --step 'release-images-pushed' 'oberth/data/release/registry-key' < <value-file>"
	if finding := releaseRefusal(t, missing, policy); finding.Command != want {
		t.Fatal("a missing registry login does not print its own grant command", finding)
	}
}

func releaseRefusal(t *testing.T, r admissioncontract.PrepareRequest, policy argoworkflow.Policy) admissioncontract.Finding {
	t.Helper()
	_, err := argoworkflow.Prepare(t.Context(), r, policy, ownHooks(t, r))
	var refused *argoworkflow.AdmissionError
	if !errors.As(err, &refused) || len(refused.Findings) != 1 {
		t.Fatal("release preparation did not give one refusal", err)
	}
	return refused.Findings[0]
}
