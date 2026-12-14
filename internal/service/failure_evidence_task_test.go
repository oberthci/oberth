package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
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
			completed := readObservation(t, f, task.TaskID)
			again := observationPayload[apicontract.WaitResult](t, completed)
			if first.Run.Detail != again.Run.Detail {
				t.Fatalf("fresh reader received different detail: %q", again.Run.Detail)
			}
			f.store.mu.Lock()
			current.Admin = !currentAdmin
			f.store.Actors[current.Fingerprint] = current
			f.store.mu.Unlock()
			changed := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
			if strings.Contains(changed.Run.Detail, "RAW_SENTINEL") == currentAdmin {
				t.Fatal("changed role received earlier projection", changed.Run.Detail)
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

// Completed Tasks keep completion facts and a run reference, never rendered runs.
func TestFailureEvidenceTaskRendersEachReaderWithoutStoredProjection(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"run_wait", "commit_wait"} {
		for _, firstAdmin := range []bool{true, false} {
			t.Run(tool+"/"+map[bool]string{true: "admin_then_scoped", false: "scoped_then_admin"}[firstAdmin], func(t *testing.T) {
				t.Parallel()
				checkCompletedTaskReaders(t, tool, firstAdmin)
			})
		}
	}
}

func checkCompletedTaskReaders(t *testing.T, tool string, firstAdmin bool) {
	t.Helper()
	f, db, path, _ := realNoticeFixture(t)
	setTaskReaderRole(f, firstAdmin)
	var args any = apicontract.RunWaitArgs{ID: runID, TimeoutS: 10}
	if tool == "commit_wait" {
		args = apicontract.WaitArgs{ID: runID, TimeoutS: 10}
	}
	task := createObservation(t, f, tool, args)
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed", Diagnostic: &stepmodel.NativeDiagnostic{Source: "workflow", Evidence: "RAW_SENTINEL"}}); err != nil {
		t.Fatal(err)
	}
	checkTaskEvidenceProjection(t, readObservation(t, f, task.TaskID), firstAdmin)
	before := taskSourceRecord(t, db, task.TaskID)
	setTaskReaderRole(f, !firstAdmin)
	checkTaskEvidenceProjection(t, readObservation(t, f, task.TaskID), !firstAdmin)
	if err := f.s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = reopenNoticeStore(t, f, path)
	// Completion and its original deadline are frozen even when read much later.
	f.offset.Store(int64(time.Hour))
	checkTaskEvidenceProjection(t, readObservation(t, f, task.TaskID), !firstAdmin)
	setTaskReaderRole(f, firstAdmin)
	checkTaskEvidenceProjection(t, readObservation(t, f, task.TaskID), firstAdmin)
	if after := taskSourceRecord(t, db, task.TaskID); !reflect.DeepEqual(before, after) {
		t.Fatal("delivery rewrote completed task")
	}
	run, err := db.Run(t.Context(), runID)
	if err != nil || run.Diagnostic == nil || run.Diagnostic.Evidence != "RAW_SENTINEL" {
		t.Fatal("source evidence lost", run, err)
	}
	// The role may change; ownership and repository scope may not.
	f.store.mu.Lock()
	current := f.store.Actors[caller().Fingerprint]
	current.Scope = []string{"different"}
	f.store.Actors[current.Fingerprint] = current
	f.store.mu.Unlock()
	requireTaskReadRefused(t, f, workerCaller(), task.TaskID)
	requireTaskReadRefused(t, f, adminCaller(), task.TaskID)
}

func setTaskReaderRole(f *fixture, admin bool) {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	current := f.store.Actors[caller().Fingerprint]
	current.Admin = admin
	f.store.Actors[current.Fingerprint] = current
}

func checkTaskEvidenceProjection(t *testing.T, task apicontract.Task, admin bool) {
	t.Helper()
	out := observationPayload[apicontract.WaitResult](t, task)
	if out.Run == nil {
		t.Fatal("completed task has no run")
	}
	if strings.Contains(out.Run.Detail, "RAW_SENTINEL") != admin || strings.Contains(out.Run.Detail, "detail withheld: admin only") == admin || out.TimedOut || out.Run.Status != stepmodel.RunFailed {
		t.Fatalf("wrong reader projection: admin=%v result=%+v", admin, out)
	}
}

func taskSourceRecord(t *testing.T, db *store.Store, id string) stateport.ObservationRecord {
	t.Helper()
	row, err := db.Observation(t.Context(), caller().Identity, id)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != "completed" || len(row.Result) != 0 || bytes.Contains(body, []byte("RAW_SENTINEL")) || bytes.Contains(body, []byte("detail withheld")) || bytes.Contains(body, []byte("structuredContent")) {
		t.Errorf("persisted reader projection: status=%s result=%d record=%s", row.Status, len(row.Result), body)
	}
	return row
}

func requireTaskReadRefused(t *testing.T, f *fixture, c apicontract.Caller, id string) {
	t.Helper()
	if result, err := f.s.ReadTask(t.Context(), c, id, false); err == nil || len(result.Result) != 0 {
		t.Fatal("unauthorized completed-task delivery", result, err)
	}
}

func TestFailureEvidenceCompletedTaskRechecksDeliveryRole(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed", Diagnostic: &stepmodel.NativeDiagnostic{Source: "workflow", Evidence: "RAW_SENTINEL"}}); err != nil {
		t.Fatal(err)
	}
	readObservation(t, f, task.TaskID)
	f.store.mu.Lock()
	current := f.store.Actors[caller().Fingerprint]
	current.Admin = true
	f.store.Actors[current.Fingerprint] = current
	f.store.mu.Unlock()
	f.c.Runs = taskReadRuns{RunStore: db, onRead: func() {
		f.store.mu.Lock()
		current.Admin = false
		f.store.Actors[current.Fingerprint] = current
		f.store.mu.Unlock()
	}}
	f.restart(t)
	if result, err := f.s.ReadTask(t.Context(), workerCaller(), task.TaskID, false); err == nil || len(result.Result) != 0 {
		t.Fatal("role changed during delivery", result, err)
	}
	row, err := db.Observation(t.Context(), current.Identity, task.TaskID)
	if err != nil || len(row.Result) != 0 {
		t.Fatal("delivery persisted rendered data", row, err)
	}
}
