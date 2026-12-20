package argojob_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type resumeFactProgress struct {
	argojob.ProgressStore
	fail bool
}

func TestResumeAvailabilityDiscoveryAfterNativePatch(t *testing.T) {
	db, native, b, _ := collectionFixture(t)
	w := native.Object
	w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, nil
	w.DeletionTimestamp = nil
	w.Status.FinishedAt = meta.NewTime(compositionClock())
	compositionOK(t, db.SaveProgress(t.Context(), b.RunID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}}}))
	r, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
	progress := &resumeFactProgress{ProgressStore: db, fail: true}
	config := argojob.Config{Runs: db, Progress: progress, Workflows: native, Pods: &fake.Pods{}, Now: compositionClock}
	err = argojob.ReleaseCollected(newTestExecutor(t, config), t.Context(), b, w.DeepCopy())
	if err == nil || slices.Contains(native.Object.Finalizers, nativebinding.RecordFinalizer) {
		t.Fatal("fixture did not lose observation after native release", err)
	}
	before, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	if before.Origin.ResumeAvailability.UID != "" {
		t.Fatal("fixture already persisted availability")
	}
	// Drop the first executor and replay the current native object, as startup
	// watch discovery does. No direct release/settlement call on the new owner.
	config.Cache = &fake.Cache{WorkflowObject: native.Object.DeepCopy()}
	restarted := newTestExecutor(t, config)
	discovered, err := argojob.RecoverCollectedAvailability(restarted, t.Context(), w.Name)
	compositionOK(t, err)
	if !discovered {
		t.Fatal("restart discarded the pending observation during the outage")
	}
	progress.fail = false
	discovered, err = argojob.RecoverCollectedAvailability(restarted, t.Context(), w.Name)
	compositionOK(t, err)
	got, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	if !discovered || !got.Origin.ResumeAvailability.Allows(b.Workflow.UID, compositionClock()) {
		t.Fatalf("restart did not recover availability: discovered=%t fact=%+v", discovered, got.Origin.ResumeAvailability)
	}
	// A stale discovery notification must not keep redoing acknowledged work.
	discovered, err = argojob.RecoverCollectedAvailability(restarted, t.Context(), w.Name)
	compositionOK(t, err)
	if discovered {
		t.Fatal("acknowledged observation remained discoverable")
	}
	svc := conditionalService(t, db, db, func(c *service.Config) {
		c.Authority = stopFinishAuthority{}
		c.Logs = availabilityNoLogs{}
		c.Now = compositionClock
	})
	caller := apicontract.Caller{Actor: requestForProgress().Actor}
	get, err := svc.PrepareRunGet(t.Context(), caller, apicontract.RunGetArgs{ID: got.ID})
	compositionOK(t, err)
	detail, err := get(t.Context())
	compositionOK(t, err)
	list, err := svc.PrepareRunList(t.Context(), caller, apicontract.RunListArgs{Repo: []string{got.Repo}})
	compositionOK(t, err)
	page, err := list(t.Context())
	compositionOK(t, err)
	if detail.Advisory != "No hold recorded. Fix and push with -o oberth.run=1." {
		t.Fatalf("recovered availability without passed work needs a full run, got %q", detail.Advisory)
	}
	requireRecoveredRunList(t, page, got.ID)
	assertResumeFactRetained(t, db, got)
}

func requireRecoveredRunList(t *testing.T, page apicontract.RunPage, id string) {
	t.Helper()
	if len(page.Runs) != 1 || page.Runs[0].ID != id {
		t.Fatal("missing recovered run in list", page)
	}
	row := page.Runs[0]
	if row.Advisory != "" || row.Next == nil || row.Next.Name != "run_logs" || row.Next.Arguments["id"] != id || row.Next.Before != "" {
		t.Fatalf("want scoped log action without detail advice, got next=%+v advisory=%q", row.Next, row.Advisory)
	}
}

func (p *resumeFactProgress) SaveProgress(ctx context.Context, id string, value stateport.Progress) error {
	if p.fail {
		return errors.New("observation store unavailable")
	}
	return p.ProgressStore.SaveProgress(ctx, id, value)
}

func TestCollectedResumeAvailabilitySurvivesRecovery(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"available", "expired", "margin", "margin ended", "stopped", "deleted", "offloaded", "no finish", "store recovery"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			db, native, b, _ := collectionFixture(t)
			w := native.Object
			w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, nil
			w.DeletionTimestamp = nil
			w.Status.FinishedAt = meta.NewTime(compositionClock())
			now := resumeAvailabilityTime(w, scenario)
			compositionOK(t, db.SaveProgress(t.Context(), b.RunID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}}}))
			before, err := db.Run(t.Context(), b.RunID)
			compositionOK(t, err)
			compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: b.RunID, Revision: before.Revision, Status: stepmodel.RunFailed}))
			finished, err := db.Run(t.Context(), b.RunID)
			compositionOK(t, err)
			progress := &resumeFactProgress{ProgressStore: db, fail: scenario == "store recovery"}
			config := argojob.Config{Runs: db, Progress: progress, Workflows: native, Pods: &fake.Pods{}, Now: func() time.Time { return now }}
			executor := newTestExecutor(t, config)
			err = argojob.ReleaseCollected(executor, t.Context(), b, native.Object.DeepCopy())
			if progress.fail {
				if err == nil {
					t.Fatal("lost store observation was acknowledged")
				}
				progress.fail = false
				// Recreate the observer after the native patch succeeded but storage failed.
				executor = newTestExecutor(t, config)
				err = argojob.ReleaseCollected(executor, t.Context(), b, native.Object.DeepCopy())
			}
			compositionOK(t, err)
			got, err := db.Run(t.Context(), b.RunID)
			compositionOK(t, err)
			if got.Revision != finished.Revision {
				t.Fatal("native fact advanced control revision", got.Revision, finished.Revision)
			}
			want := scenario == "available" || scenario == "margin" || scenario == "store recovery"
			fact := got.Origin.ResumeAvailability
			if fact.Allows(got.Origin.NativeUID(), now) != want {
				t.Fatalf("availability=%+v want=%t", fact, want)
			}
			if want && !fact.Until.Equal(compositionClock().Add(24*time.Hour-argojob.ResumeMargin)) {
				t.Fatal("native margin not retained", fact)
			}
			assertResumeFactRetained(t, db, got)
		})
	}
}

func resumeAvailabilityTime(w *wf.Workflow, scenario string) time.Time {
	now := compositionClock()
	switch scenario {
	case "expired":
		now = now.Add(25 * time.Hour)
	case "margin":
		now = now.Add(24*time.Hour - argojob.ResumeMargin)
	case "margin ended":
		now = now.Add(24*time.Hour - argojob.ResumeMargin + time.Nanosecond)
	case "stopped":
		w.Spec.Shutdown = wf.ShutdownStrategyStop
	case "deleted":
		w.DeletionTimestamp = &w.Status.FinishedAt
	case "offloaded":
		w.Status.OffloadNodeStatusVersion = "offload"
	case "no finish":
		w.Status.FinishedAt = meta.Time{}
	}
	return now
}

func assertResumeFactRetained(t *testing.T, db *store.Store, got stateport.Run) {
	t.Helper()
	fact := got.Origin.ResumeAvailability

	rows, err := db.Runs(t.Context(), stateport.RunFilter{Repositories: []string{got.Repo}, Limit: 1})
	compositionOK(t, err)
	if len(rows) != 1 || rows[0].Origin.ResumeAvailability != fact || rows[0].Failed != 1 || rows[0].Revision != got.Revision {
		t.Fatal("summary lost native fact or changed control revision", rows)
	}
	// Unrelated later progress preserves the private fact; a rebound Workflow cannot replace it.
	steps, err := db.Steps(t.Context(), got.ID)
	compositionOK(t, err)
	compositionOK(t, db.SaveProgress(t.Context(), got.ID, stateport.Progress{Steps: steps}))
	wrong := fact
	wrong.UID = "other-workflow"
	if err = db.SaveProgress(t.Context(), got.ID, stateport.Progress{Resume: &wrong}); err == nil {
		t.Fatal("wrong native UID accepted")
	}
	reloaded, err := db.Run(t.Context(), got.ID)
	compositionOK(t, err)
	if reloaded.Origin.ResumeAvailability != fact {
		t.Fatal("unrelated observation lost resume fact")
	}
}
