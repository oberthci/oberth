package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func admittedNoticePlan(t *testing.T, r stateport.Run, selector string) admissioncontract.Plan {
	t.Helper()
	names := strings.Split(selector, ".")
	document := []byte(`{"apiVersion":"argoproj.io/v1alpha1","kind":"Workflow","spec":{"entrypoint":"main","templates":[
{"name":"main","dag":{"tasks":[{"name":"` + names[0] + `","template":"middle"}]}},
{"name":"middle","dag":{"tasks":[{"name":"` + names[1] + `","template":"inner"}]}},
{"name":"inner","dag":{"tasks":[{"name":"` + names[2] + `","template":"build"}]}},
{"name":"build","container":{"image":"example.test/build:1","command":["true"]}}]}}`)
	pipeline, err := identityname.Name(identityname.Key{Repository: r.Repo}, identityname.PipelineCI)
	if err != nil {
		t.Fatal(err)
	}
	file, blob := ".oberth/build.yaml", strings.Repeat("b", 40)
	request := admissioncontract.PrepareRequest{
		Mode: admissioncontract.ModeSubmit, RunID: r.ID, Repository: r.Repo, Ref: r.Ref,
		ObjectSHA: r.ObjectSHA, CommitSHA: *r.CommitSHA, Trigger: r.Origin.Trigger,
		SelectedFile: file, FileBlob: blob, Document: document,
		SourceReceipt: sourcecontract.Receipt{Version: 1,
			Revision:  sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA},
			ObjectSHA: r.ObjectSHA, File: file, Blob: blob, DocumentDigest: sourcecontract.Digest(document)},
		IdentityRequest: admissioncontract.IdentityRequest{Namespace: "ci", PipelineAccount: pipeline},
	}
	executor := argojob.New(argojob.Config{Accounts: nativefake.Accounts{Names: map[string]string{pipeline: "step-uid"}}})
	hooks := executor.Hooks(nativebinding.Preparation{Repository: r.Repo, File: file, Assist: true, HelperImage: "example.test/helper:1"})
	prepared, err := argoworkflow.Prepare(t.Context(), request, argoworkflow.Policy{}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	plan := prepared.View().Plan
	if len(plan.Entries) != 1 || plan.Entries[0].Path != selector || !plan.Entries[0].HoldEligible || !plan.Entries[0].HoldArmed {
		t.Fatal("long static selector did not admit and arm", plan)
	}
	return plan
}
