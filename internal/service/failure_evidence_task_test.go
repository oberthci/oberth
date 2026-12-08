package service_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFailureEvidenceTaskUsesCurrentDisclosureRole(t *testing.T) {
	for _, currentAdmin := range []bool{false, true} {
		t.Run(map[bool]string{false: "scoped", true: "admin"}[currentAdmin], func(t *testing.T) {
			f, _, _, _ := realNoticeFixture(t)
			f.store.mu.Lock()
			current := f.store.Actors[caller().Fingerprint]
			current.Admin = currentAdmin
			f.store.Actors[current.Fingerprint] = current
			f.store.mu.Unlock()
			task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
			if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed", Diagnostic: &stepmodel.NativeDiagnostic{Source: "workflow", Evidence: "RAW_SENTINEL"}}); err != nil {
				t.Fatal(err)
			}
			// The request's role differs from the current authority and the task's role.
			stale := workerCaller()
			stale.Actor = current
			stale.Actor.Admin = !currentAdmin
			got, err := f.s.ReadTask(t.Context(), stale, task.TaskID, false)
			if err != nil {
				t.Fatal(err)
			}
			first := observationPayload[apicontract.WaitResult](t, got)
			if strings.Contains(first.Run.Detail, "RAW_SENTINEL") != currentAdmin || strings.Contains(first.Run.Detail, "detail withheld: admin only") == currentAdmin {
				t.Errorf("task used stale disclosure role: %q", first.Run.Detail)
			}
			cached := readObservation(t, f, task.TaskID)
			again := observationPayload[apicontract.WaitResult](t, cached)
			if first.Run.Detail != again.Run.Detail {
				t.Fatalf("fresh reader received different persisted detail: %q", again.Run.Detail)
			}
			f.store.mu.Lock()
			current.Admin = !currentAdmin
			f.store.Actors[current.Fingerprint] = current
			f.store.mu.Unlock()
			if result, err := f.s.ReadTask(t.Context(), workerCaller(), task.TaskID, false); err == nil || len(result.Result) != 0 {
				t.Fatal("different role received frozen result", result, err)
			}
		})
	}
}

func TestFailureEvidenceTaskRechecksBeforeCaching(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	f.store.mu.Lock()
	current := f.store.Actors[caller().Fingerprint]
	current.Admin = true
	f.store.Actors[current.Fingerprint] = current
	f.store.mu.Unlock()
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed", Diagnostic: &stepmodel.NativeDiagnostic{Source: "workflow", Evidence: "RAW_SENTINEL"}}); err != nil {
		t.Fatal(err)
	}
	before, err := db.Observation(t.Context(), current.Identity, task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	f.c.Runs = taskReadRuns{RunStore: db, onRead: func() {
		f.store.mu.Lock()
		current.Admin = false
		f.store.Actors[current.Fingerprint] = current
		f.store.mu.Unlock()
	}}
	f.restart(t)
	if result, err := f.s.ReadTask(t.Context(), workerCaller(), task.TaskID, false); err == nil || len(result.Result) != 0 {
		t.Fatalf("demoted task result: status=%s bytes=%d error=%v", result.Status, len(result.Result), err)
	}
	saved, err := db.Observation(t.Context(), current.Identity, task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Status != "working" || saved.Revision != before.Revision || !bytes.Equal(saved.Result, before.Result) {
		t.Fatal("task changed after authority loss")
	}
}

type taskReadRuns struct {
	service.RunStore
	onRead func()
}

func (r taskReadRuns) Run(ctx context.Context, id string) (stateport.Run, error) {
	r.onRead()
	return r.RunStore.Run(ctx, id)
}
