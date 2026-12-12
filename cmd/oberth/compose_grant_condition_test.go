//go:build linux

package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestComposedGrantConditionUsesFreshForgeHistory(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	document := strings.Replace(composedWorkflow, "  - name: build\n", "  - name: build\n    metadata:\n      annotations:\n        "+argoworkflow.SecretPathsAnnotation+": ci/private\n", 1)
	f.git.Write(t, ".oberth/build.yaml", []byte(document))
	commit := f.git.CommitFile(t, "conditional grant consumer")
	f.git.Git(t, f.git.Work, "push", f.git.Bare, "HEAD:refs/heads/main")
	settings, err := decodeRuntime(f.config.Runtime)
	if err != nil {
		t.Fatal(err)
	}
	settings.HelperImage = "oberth.ci/oberth@sha256:" + strings.Repeat("b", 64)
	f.config.Runtime, err = json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	remote := f.administratorClient(t)
	grant := apicontract.AccessAllowArgs{Repo: gittest.Repository, Workflow: ".oberth/build.yaml", Step: "build", Secret: "ci/private", DefaultBranchOnly: true}
	if err := remote.Invoke(t.Context(), "access_allow", grant, nil); err != nil {
		t.Fatal(err)
	}
	// This is an authority inspection without a run or source locator.
	request := app.Request{Assist: new(false), RepositoryID: 1, Repository: gittest.Repository, Ref: sourcecontract.Ref{Name: "refs/heads/main", ObjectSHA: commit, CommitSHA: commit}, Trigger: model.TriggerBranch, Actor: f.joinedActor(t)}
	f.checkConditionalAdmission(t, request, "")
	request.Ref.Name = "refs/heads/topic"
	f.checkConditionalAdmission(t, request, admissioncontract.CredentialWithheldReason)
	request.Ref.Name = "refs/heads/main"
	f.git.Git(t, f.git.Bare, "update-ref", "refs/heads/main", f.git.Commit)
	f.checkConditionalAdmission(t, request, admissioncontract.CredentialWithheldReason)
	if err := os.Rename(f.git.Bare, f.git.Bare+".offline"); err != nil {
		t.Fatal(err)
	}
	f.checkConditionalAdmission(t, request, admissioncontract.CredentialUnverifiedReason)
}

func (f *composedFixture) checkConditionalAdmission(t *testing.T, r app.Request, reason string) {
	t.Helper()
	prepared, err := f.owners.wiring.Check(t.Context(), r)
	if err != nil || prepared == nil {
		t.Fatal("condition refused admission", err)
	}
	v := prepared.View()
	if len(v.Grants) != 1 || v.Grants[0].Path != "ci/private" || v.Grants[0].WithheldReason != reason {
		t.Fatal("grant condition lost", v.Grants)
	}
	if len(v.Plan.Entries) != 1 || v.Plan.Entries[0].CredentialReason != reason || v.Plan.Entries[0].HoldArmed {
		t.Fatal("step lost withheld reason", v.Plan)
	}
}
