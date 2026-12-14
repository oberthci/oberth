package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestTaskOrphanQuotaReclaimedAtDeadline(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	first := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, TimeoutS: 1})
	for range 63 {
		createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, TimeoutS: 1})
	}
	raw, _ := json.Marshal(apicontract.RunWaitArgs{ID: runID})
	_, err := f.s.CreateTask(t.Context(), workerCaller(), "run_wait", raw)
	requireCode(t, err, publicerr.Unavailable)
	f.offset.Store(int64(2 * time.Second))
	createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	old := observationPayload[apicontract.WaitResult](t, readObservation(t, f, first.TaskID))
	if !old.TimedOut {
		t.Fatal("orphan quota was reclaimed without preserving its result", old)
	}
}

func TestTaskRetainedQuotaAndExpiry(t *testing.T) {
	t.Parallel()
	f, db, _, _ := realNoticeFixture(t)
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	if _, err := f.s.ReadTask(t.Context(), workerCaller(), v.TaskID, true); err != nil {
		t.Fatal(err)
	}
	row, err := db.Observation(t.Context(), caller().Identity, v.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	for range 1023 {
		row.ID = f.nextID()
		if err := db.InsertObservation(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(apicontract.RunWaitArgs{ID: runID})
	_, err = f.s.CreateTask(t.Context(), workerCaller(), "run_wait", raw)
	requireCode(t, err, publicerr.Unavailable)
	f.offset.Store(int64(26 * time.Hour))
	createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	if _, err := f.s.ReadTask(t.Context(), workerCaller(), v.TaskID, false); err == nil {
		t.Fatal("expired retained result remained readable")
	}
}

func TestTaskCachedResultReauthenticatesAndRenewsIdentity(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	if _, err := f.s.ReadTask(t.Context(), workerCaller(), v.TaskID, true); err != nil {
		t.Fatal(err)
	}
	delete(f.store.Actors, caller().Fingerprint)
	if _, err := f.s.ReadTask(t.Context(), workerCaller(), v.TaskID, false); err == nil {
		t.Fatal("revoked credential read a cached result")
	}
	renewed := workerCaller()
	renewed.Actor.Fingerprint = "renewed"
	f.store.Actors[renewed.Actor.Fingerprint] = renewed.Actor
	if got, err := f.s.ReadTask(t.Context(), renewed, v.TaskID, false); err != nil || got.Status != "cancelled" {
		t.Fatal("renewed same identity lost its observation", got, err)
	}
	renewed.Actor.Scope = []string{"different"}
	f.store.Actors[renewed.Actor.Fingerprint] = renewed.Actor
	if _, err := f.s.ReadTask(t.Context(), renewed, v.TaskID, true); err == nil {
		t.Fatal("changed scope cancelled a cached observation")
	}
}

func TestTaskResultSurvivesDatabaseReopen(t *testing.T) {
	f, db, path, _ := realNoticeFixture(t)
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = reopenNoticeStore(t, f, path)
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed"}); err != nil {
		t.Fatal(err)
	}
	before := readObservation(t, f, v.TaskID)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopenNoticeStore(t, f, path)
	after := readObservation(t, f, v.TaskID)
	if before.Status != "completed" || !bytes.Equal(before.Result, after.Result) || !before.LastUpdatedAt.Equal(after.LastUpdatedAt) {
		t.Fatal("reopening lost or rewrote the durable result", before, after)
	}
}

func TestTaskCompletionAndCancellationHaveOneWinner(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() { _, _ = f.s.ReadTask(t.Context(), workerCaller(), v.TaskID, i%2 == 0) })
	}
	wg.Wait()
	before := readObservation(t, f, v.TaskID)
	after, err := f.s.ReadTask(t.Context(), workerCaller(), v.TaskID, true)
	if err != nil || before.Status == "working" || before.Status != after.Status || !bytes.Equal(before.Result, after.Result) {
		t.Fatal("terminal winner changed", before, after, err)
	}
}

func TestTaskSavesLiveHoldAtFinishedRegistration(t *testing.T) {
	f, db, _, h := realNoticeFixture(t)
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	binding := nativebinding.RunBinding{RunID: r.ID, RepositoryID: r.RepositoryID, Revision: sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA}, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest, Workflow: nativebinding.Object{Namespace: "runs", Name: "workflow", UID: "uid"}}
	if err := db.BindWorkflow(t.Context(), stateport.Action{Actor: caller().Identity}, binding); err != nil {
		t.Fatal(err)
	}
	f.holds.setLive(runID, []model.LiveHold{{HeldNotice: h, PodName: "held-pod"}})
	finished := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	f.holds.setLive(runID, nil)
	held := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: finished.TaskID})
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, held.TaskID))
	if len(out.HeldNotices) != 1 || out.HeldNotices[0].PodUID != h.PodUID {
		t.Fatal("release between registrations lost the saved live hold", out)
	}
}

func TestTaskHoldBookkeepingOverflowIsIncomplete(t *testing.T) {
	t.Parallel()
	f, _, _, h := realNoticeFixture(t)
	for i := range 260 {
		h.PodUID = fmt.Sprintf("pod-%d", i)
		if err := f.s.Held(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	after := ""
	for i := range 8 {
		v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: after})
		out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, v.TaskID))
		if len(out.HeldNotices) != 32 || out.HoldsDrained {
			t.Fatal("partial history was dropped or marked drained", out)
		}
		if i == 7 && !out.SnapshotNeeded {
			t.Fatal("bounded bookkeeping silently lost notices", out)
		}
		after = v.TaskID
	}
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: after})
	if got := readObservation(t, f, v.TaskID); got.Status != "working" {
		t.Fatal("unchanged overflow created a completion loop", got)
	}
}

func TestTaskAnyDeadlineKeepsEarlierChange(t *testing.T) {
	f, _, _, h := realNoticeFixture(t)
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "any", TimeoutS: 10})
	f.offset.Store(int64(9 * time.Second))
	h.HeldSince = f.c.Now()
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	f.offset.Store(int64(11 * time.Second))
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed"}); err != nil {
		t.Fatal(err)
	}
	f.offset.Store(int64(12 * time.Second))
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, v.TaskID))
	if out.TimedOut || out.SnapshotNeeded {
		t.Fatal("late terminal state erased a proven earlier change", out)
	}
}

type observationReadFailure struct{ service.RunStore }

func (observationReadFailure) Run(context.Context, string) (stateport.Run, error) {
	return stateport.Run{}, errors.New("private observation dependency")
}

func TestTaskEvaluationErrorIsPrivateAndImmutable(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	f.c.Runs = observationReadFailure{db}
	f.restart(t)
	failed := readObservation(t, f, v.TaskID)
	if failed.Status != "failed" || !strings.Contains(string(failed.Error), `"code":-32603`) || strings.Contains(string(failed.Error), "private observation dependency") || len(failed.Result) != 0 {
		t.Fatal("evaluation error lost its private protocol receipt", failed)
	}
	f.c.Runs = db
	f.restart(t)
	after := readObservation(t, f, v.TaskID)
	if after.Status != "failed" || !bytes.Equal(after.Error, failed.Error) {
		t.Fatal("later readable state rewrote a frozen failure", after)
	}
}
