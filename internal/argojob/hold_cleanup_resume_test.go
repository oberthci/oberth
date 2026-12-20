package argojob

import (
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPushResumeRetriesRetiredLockWaiter(t *testing.T) {
	f, sealed := holdCleanupCase(t)
	w := f.native.w
	w.Finalizers = nil
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowFailed, meta.NewTime(f.e.config.Now())
	f.node("paused", wf.NodeFailed, nil)
	// Argo's ReleaseAll clears a waiter's lock status when the Workflow ends.
	waiter := w.Status.Nodes["sibling"]
	waiter.SynchronizationStatus = nil
	w.Status.Nodes[waiter.ID] = waiter
	plan := f.plan
	for _, path := range []string{"cleanup", "lock-dependent", "onExit"} {
		plan.Entries = append(plan.Entries, admissioncontract.PlanEntry{Path: path, Name: path, Template: "leaf"})
	}
	resumed, err := PlanResume(t.Context(), ResumeInput{
		Workflow: w, Predecessor: f.t.binding, Sealed: admissioncontract.PreparedView{Workflow: sealed, Plan: plan},
		RunID: "successor", Commit: f.t.binding.Revision.Commit, Now: f.e.config.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, found := resumed.Workflow.Status.Nodes["sibling"]; found || !slices.Contains(resumed.Remaining, "sibling") {
		t.Fatal("the predecessor's omission survived into the successor", resumed.Remaining)
	}
	if resumed.Workflow.Spec.Templates[0].DAG.Target != "" || w.Status.Nodes["sibling"].Phase != wf.NodeOmitted {
		t.Fatal("retry kept the cleanup target or changed the predecessor")
	}
}
