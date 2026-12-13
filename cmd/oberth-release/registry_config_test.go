package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestReleaseMissingRegistryKeyRefusesBeforeSigning(t *testing.T) {
	for _, which := range []string{"absent", "error", "no-reader"} {
		t.Run(which, func(t *testing.T) { checkRegistryKeyPreflight(t, which) })
	}
}
func checkRegistryKeyPreflight(t *testing.T, which string) {
	t.Helper()
	r := ownRequest(ownWorkflow(t, "release"), "release", model.TriggerTag)
	r.Grants = releaseGrants(r)
	p := ownPolicy()
	p.Release = true
	r.Grants = append(r.Grants, admissioncontract.GrantEvidence{Repository: r.Repository, File: r.SelectedFile, Step: "unused", Kind: "secret", Path: "unused/key", Revision: "1", State: admissioncontract.StateVerified})
	p.SecretPresent = func(_ context.Context, g admissioncontract.GrantEvidence) (bool, error) {
		if g.Step == "unused" {
			t.Fatal("unused grant caused a metadata lookup")
		}
		if g.Path != "oberth/data/release/registry-key" {
			return true, nil
		}
		return which == "error", map[string]error{"error": errors.New("fixture-private-material")}[which]
	}
	if which == "no-reader" {
		p.SecretPresent = nil
	}
	called := false
	hooks := ownHooks(t, r)
	hooks.TransformNative = func(context.Context, *wf.Workflow, admissioncontract.TransformInput) error { called = true; return nil }
	prepared, err := argoworkflow.Prepare(t.Context(), r, p, hooks)
	if (prepared != nil) != called {
		t.Fatal("native preparation and seal disagree", err)
	}
	checkRegistryPreflightResult(t, which, err, called)
}

func checkRegistryPreflightResult(t *testing.T, which string, err error, reached bool) {
	t.Helper()
	if which == "error" {
		if err != nil || !reached {
			t.Fatal("unknown key presence refused an authorized release", err)
		}
		return
	}
	if err == nil || reached || strings.Contains(err.Error(), "oberth secret put") != (which == "absent") || !strings.Contains(err.Error(), "release-images-pushed") {
		t.Fatal("missing key reached signing/native preparation", err)
	}
	reason := "Secret presence check failed."
	if which == "absent" {
		reason = "Secret value is absent."
	}
	if !strings.Contains(err.Error(), reason) || strings.Contains(err.Error(), "fixture-private-material") {
		t.Fatal("preflight cause was lost or private detail escaped")
	}
}
