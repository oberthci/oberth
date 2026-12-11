package argojob_test

import (
	"context"
	"errors"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type resumeFactProgress struct {
	argojob.ProgressStore
	fail bool
}

func (p *resumeFactProgress) SaveProgress(ctx context.Context, id string, value stateport.Progress) error {
	if p.fail {
		return errors.New("observation store unavailable")
	}
	return p.ProgressStore.SaveProgress(ctx, id, value)
}

func TestCollectedResumeAvailabilitySurvivesRecovery(t *testing.T) {
	for _, scenario := range []string{"available", "expired", "margin", "margin ended", "stopped", "deleted", "offloaded", "no finish", "store recovery"} {
		t.Run(scenario, func(t *testing.T) {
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
			executor := argojob.New(config)
			err = argojob.ReleaseCollected(executor, t.Context(), b, native.Object.DeepCopy())
			if progress.fail {
				if err == nil {
					t.Fatal("lost store observation was acknowledged")
				}
				progress.fail = false
				// Recreate the observer after the native patch succeeded but storage failed.
				executor = argojob.New(config)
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
