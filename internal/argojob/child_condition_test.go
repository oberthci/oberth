package argojob_test

import (
	"context"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/cronsync"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func conditionedChildFixture(t *testing.T) *childFixture {
	t.Helper()
	f := newChildFixture(t)
	f.config.Admit = func(_ context.Context, r cronsync.Preparation) (*admissioncontract.PreparedAdmission, error) {
		v := childAdmission(r)
		v.Grants = []admissioncontract.GrantEvidence{{DefaultBranchOnly: true, Repository: v.Repository, File: ".oberth/build.yaml", Step: "build", Kind: "identity", Path: "identity", Audience: "publisher", State: admissioncontract.StateUnknown, WithheldReason: admissioncontract.CredentialWithheldReason}}
		v.Workflow.Spec.Suspend = new(true)
		return admissioncontract.Seal(v)
	}
	var err error
	f.syncer, err = cronsync.New(f.config)
	compositionOK(t, err)
	compositionOK(t, f.syncer.SyncAll(t.Context()))
	f.parent, err = f.native.Get(t.Context(), f.parent.Name, meta.GetOptions{})
	compositionOK(t, err)
	f.child = f.fire(t)
	return f
}

func decideConditionChild(_ context.Context, v admissioncontract.PreparedView, _ int64) (*admissioncontract.PreparedAdmission, error) {
	v.Workflow.Spec.Suspend = nil
	v.Workflow.Spec.Templates[0].ServiceAccountName = "default-only-child"
	return admissioncontract.Seal(v)
}

func TestConditionedChildAcceptancePrecedesNativeReleaseAndSurvivesRestart(t *testing.T) {
	f := conditionedChildFixture(t)
	c := f.executorConfig()
	c.PrepareChild = decideConditionChild
	c.ChildRuns = interruptedChildStore{Store: f.s, committed: true}
	if err := argojob.New(c).RecordChildForTest(t.Context(), f.child); err == nil {
		t.Fatal("interrupted acceptance was hidden")
	}
	if f.child.Spec.Suspend == nil || !*f.child.Spec.Suspend {
		t.Fatal("child ran before durable acceptance")
	}
	c.ChildRuns = f.s
	c.PrepareChild = func(context.Context, admissioncontract.PreparedView, int64) (*admissioncontract.PreparedAdmission, error) {
		t.Fatal("restart changed a committed child decision")
		return nil, nil
	}
	e := argojob.New(c)
	compositionOK(t, e.RecordChildForTest(t.Context(), f.child))
	w, err := c.Workflows.Get(t.Context(), f.child.Name, meta.GetOptions{})
	compositionOK(t, err)
	if w.Spec.Suspend != nil && *w.Spec.Suspend || w.Spec.Templates[0].ServiceAccountName != "default-only-child" || w.UID != f.child.UID {
		t.Fatal("child native release did not repair the saved decision")
	}
	compositionOK(t, e.RecordChildForTest(t.Context(), w))
}

func TestConditionedChildWithoutFreshDecisionStaysSuspended(t *testing.T) {
	f := conditionedChildFixture(t)
	c := f.executorConfig()
	if err := argojob.New(c).RecordChildForTest(t.Context(), f.child); err == nil {
		t.Fatal("child inherited parent credentials without fresh admission")
	}
	w, err := c.Workflows.Get(t.Context(), f.child.Name, meta.GetOptions{})
	compositionOK(t, err)
	if w.Spec.Suspend == nil || !*w.Spec.Suspend {
		t.Fatal("unadmitted child was released")
	}
}

func TestConditionedChildRejectsDriftBeforeNativeRelease(t *testing.T) {
	for name, change := range map[string]func(*wf.Workflow){
		"template": func(w *wf.Workflow) { w.Spec.Templates[0].Container.Image = "different" },
		"resume":   func(w *wf.Workflow) { w.Spec.Suspend = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := conditionedChildFixture(t)
			c := f.executorConfig()
			c.PrepareChild = decideConditionChild
			c.ChildRuns = interruptedChildStore{Store: f.s, committed: true}
			if err := argojob.New(c).RecordChildForTest(t.Context(), f.child); err == nil {
				t.Fatal("interruption was hidden")
			}
			change(f.child)
			c.ChildRuns = f.s
			if err := argojob.New(c).RecordChildForTest(t.Context(), f.child); err == nil {
				t.Fatal("changed pending child gained the committed credential decision")
			}
		})
	}
}
