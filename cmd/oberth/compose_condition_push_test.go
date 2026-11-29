//go:build linux

package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestComposedDefaultPushDecidesConditionAfterForgeMoves(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.secretBackend(t)
	f.prepareSecretCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.putConditionalFixtures(t)
	f.bindOperatorPush(t)
	f.git.Write(t, "advance.txt", []byte("post-push default source\n"))
	commit := f.git.CommitFile(t, "default conditional push")
	if out, err := f.pushResult(t, "refs/heads/main", "-o", "oberth.run=1"); err != nil {
		t.Fatal("default push refused", out, err)
	}
	r := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.Ref == "refs/heads/main" && r.Origin.WorkflowUID != "" })
	assertConditionedPushAdmission(t, r, commit)
	f.deliverSource(t, r)
}

func assertConditionedPushAdmission(t *testing.T, r stateport.Run, commit string) {
	t.Helper()
	if r.CommitSHA == nil || *r.CommitSHA != commit || len(r.Admission.Grants) != 2 {
		t.Fatal("default push did not use its new head")
	}
	for _, grant := range r.Admission.Grants {
		if grant.DefaultBranchOnly && grant.WithheldReason != "" {
			t.Fatal("default push kept pre-push withholding")
		}
	}
	want, err := identityname.Name(identityname.Key{Repository: gittest.Repository, File: ".oberth/build.yaml", Step: "build"}, identityname.StepCIDefault)
	if err != nil || r.Admission.Workflow.Spec.Templates[0].ServiceAccountName != want {
		t.Fatal("default push lacked the conditioned principal", err)
	}
	if strings.Contains(r.Admission.Plan.Entries[0].CredentialReason, "withheld") {
		t.Fatal("default push retained withheld reason")
	}
}
