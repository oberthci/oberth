package argoworkflow

import (
	"encoding/json"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"testing"
)

func TestAuthorCommitDeclaration(t *testing.T) {
	for _, secret := range []bool{false, true} {
		w := sourceWorkflow()
		w.Spec.Templates[0].Metadata = wf.Metadata{Annotations: map[string]string{"oberth.ci/repair": "commit"}}
		if secret {
			declareSecretPaths(&w.Spec.Templates[0], "team/key")
		}
		raw, _ := json.Marshal(w)
		decoded, err := Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		entry := holdPlanFor(t, decoded, requestFor(t, decoded), Policy{}).Entries[0]
		if entry.HoldEligible || entry.HoldArmed || entry.HoldPatchOnly != "" || entry.HoldRefusal != "author: needs a commit" {
			t.Fatalf("declaration did not refuse hold: %+v", entry)
		}
		if len(entry.UnarmedReason()) > 40 {
			t.Fatal(entry.UnarmedReason())
		}
	}
}

func TestAuthorRepairDeclarationRejectsUnknownValues(t *testing.T) {
	for _, value := range []string{"", "true", "workspace", "{{inputs.parameters.mode}}"} {
		w := simpleWorkflow()
		w.Spec.Templates[0].Metadata = wf.Metadata{Annotations: map[string]string{"oberth.ci/repair": value}}
		_, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
		if err == nil {
			t.Fatalf("invalid declaration accepted: %q", value)
		}
	}
}

func TestAuthorRepairDeclarationPassesAdmission(t *testing.T) {
	w := simpleWorkflow()
	w.Spec.Templates[0].Metadata = wf.Metadata{Annotations: map[string]string{"oberth.ci/repair": "commit"}}
	prepared, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
	if err != nil {
		t.Fatal(err)
	}
	if prepared.View().Plan.Entries[0].HoldRefusal != "author: needs a commit" {
		t.Fatal(prepared.View().Plan)
	}
}

func TestAuthorRepairDeclarationStaysOnItsTemplate(t *testing.T) {
	w := simpleWorkflow()
	blocked := w.Spec.Templates[0]
	blocked.Name = "blocked"
	blocked.Metadata = wf.Metadata{Annotations: map[string]string{"oberth.ci/repair": "commit"}}
	ordinary := w.Spec.Templates[0]
	ordinary.Name = "ordinary"
	w.Spec.Templates = []wf.Template{{Name: "main", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "blocked", Template: "blocked"}, {Name: "ordinary", Template: "ordinary"}}}}, blocked, ordinary}
	prepared, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, entry := range prepared.View().Plan.Entries {
		switch entry.Template {
		case "blocked":
			if entry.HoldEligible || entry.HoldRefusal != "author: needs a commit" {
				t.Fatal(entry)
			}
			seen++
		case "ordinary":
			if !entry.HoldEligible || entry.HoldRefusal != "" {
				t.Fatal(entry)
			}
			seen++
		}
	}
	if seen != 2 {
		t.Fatal(prepared.View().Plan)
	}
}
