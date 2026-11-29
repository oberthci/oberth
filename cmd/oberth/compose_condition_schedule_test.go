//go:build linux

package main

import (
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestComposedScheduleChildrenDecideConditionFromFreshHead(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.secretBackend(t)
	f.prepareSecretCommit(t)
	doc := f.git.Git(t, f.git.Work, "show", "HEAD:.oberth/build.yaml")
	commit := f.prepareScheduledDocument(t, doc)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.putConditionalFixtures(t)
	parent := f.scheduledParent(t, commit)
	if parent.Spec.WorkflowSpec.Suspend == nil || !*parent.Spec.WorkflowSpec.Suspend {
		t.Fatal("conditioned parent can start before child admission")
	}
	conditioned, err := identityname.Name(identityname.Key{Repository: gittest.Repository, File: ".oberth/build.yaml", Step: "build"}, identityname.StepCIDefault)
	if err != nil {
		t.Fatal(err)
	}
	if parent.Spec.WorkflowSpec.Templates[0].ServiceAccountName == conditioned {
		t.Fatal("reusable parent carries a conditioned principal")
	}
	first := f.fireScheduledChild(t, parent, "801")
	r := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.ID == first.Name && r.Origin.WorkflowUID != "" })
	assertConditionedScheduleChild(t, r, conditioned, true)
	f.awaitConditionChildSpec(t, r)
	f.deliverLocated(t, r, "scheduled", nil)
	orphan := strings.TrimSpace(f.git.Git(t, f.git.Work, "commit-tree", commit+"^{tree}", "-m", "replace default ancestry"))
	f.git.Git(t, f.git.Work, "push", "--force", f.git.Bare, orphan+":refs/heads/main")
	second := f.fireScheduledChild(t, parent, "802")
	r = f.waitMatchingRun(t, func(r stateport.Run) bool { return r.ID == second.Name && r.Origin.WorkflowUID != "" })
	assertConditionedScheduleChild(t, r, conditioned, false)
	f.awaitConditionChildSpec(t, r)
	f.deliverLocated(t, r, "scheduled", nil)
}

func assertConditionedScheduleChild(t *testing.T, r stateport.Run, conditioned string, delivered bool) {
	t.Helper()
	if delivered {
		if r.Admission.Workflow.Spec.Templates[0].ServiceAccountName != conditioned || r.Admission.Plan.Entries[0].CredentialReason != "" {
			t.Fatal("fresh default child was withheld")
		}
		return
	}
	if r.Admission.Plan.Entries[0].CredentialReason != admissioncontract.CredentialWithheldReason || r.Admission.Workflow.Spec.Templates[0].ServiceAccountName == conditioned {
		t.Fatal("child inherited its parent's stale credential decision")
	}
}

func (f *composedFixture) awaitConditionChildSpec(t *testing.T, r stateport.Run) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("child native spec was not released")
		case <-ticker.C:
			w, err := f.argo.ArgoprojV1alpha1().Workflows(f.config.PipelineNamespace).Get(t.Context(), r.ID, meta.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if w.Spec.Suspend != nil && *w.Spec.Suspend {
				continue
			}
			f.checkConditionChildSpec(t, r, w)
			return
		}
	}
}

func (f *composedFixture) checkConditionChildSpec(t *testing.T, r stateport.Run, w *wf.Workflow) {
	t.Helper()
	digest, err := admissioncontract.ChildSpecDigest(w.Spec, wf.ShutdownStrategy(""))
	if err != nil || digest != r.Admission.SpecDigest {
		t.Fatal("released child differs from sealed decision", err)
	}
	live, err := f.owners.c.store.Run(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := f.owners.c.store.ChildProof(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := (scheduleChildren{f.owners.c}).VerifyChild(w, proof); err != nil {
		t.Fatal("released child custody differs", err)
	}
	if w.Annotations[nativebinding.AdmissionAnnotation] != r.Admission.Workflow.Annotations[nativebinding.AdmissionAnnotation] {
		t.Fatal("released child admission annotation differs")
	}
	if live.Status == "failed" {
		t.Fatal("decided child failed observation", live.Detail)
	}
}
