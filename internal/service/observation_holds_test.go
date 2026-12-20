package service_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func observationHoldFixture(t *testing.T) (*fixture, *store.Store, model.LiveHold) {
	t.Helper()
	f, db, _, notice := realNoticeFixture(t)
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	binding := nativebinding.RunBinding{RunID: r.ID, RepositoryID: r.RepositoryID, Revision: sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA}, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest, Workflow: nativebinding.Object{Namespace: "runs", Name: "workflow", UID: "uid"}}
	if err := db.BindWorkflow(t.Context(), stateport.Action{Actor: caller().Identity}, binding); err != nil {
		t.Fatal(err)
	}
	notice.Actionable = true
	h := model.LiveHold{HeldNotice: notice, PodName: "held-pod", State: "held"}
	f.holds.setLive(runID, []model.LiveHold{h})
	return f, db, h
}

func requireObservationDeliveries(t *testing.T, db *store.Store, id string, count int) {
	t.Helper()
	row, err := db.Observation(t.Context(), caller().Identity, id)
	if err != nil {
		t.Fatal(err)
	}
	var state struct{ Delivered []string }
	if err := json.Unmarshal(row.State, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Delivered) != count {
		t.Fatalf("delivered identities = %d, want %d", len(state.Delivered), count)
	}
}

func requireObservationHold(t *testing.T, task apicontract.Task, h model.HeldNotice) {
	t.Helper()
	out := observationPayload[apicontract.WaitResult](t, task)
	if len(out.HeldNotices) != 1 || !reflect.DeepEqual(out.HeldNotices[0], h) || out.TimedOut || out.SnapshotNeeded {
		t.Fatal("hold delivery lost its identity or readiness", out)
	}
}

func TestTaskHoldReadinessSources(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"live", "journal", "saved"} {
		for _, reason := range []string{"run is still finishing", "starting"} {
			t.Run(source+"/"+reason, func(t *testing.T) {
				t.Parallel()
				checkTaskHoldReadinessSource(t, source, reason)
			})
		}
	}
}

func checkTaskHoldReadinessSource(t *testing.T, source, reason string) {
	t.Helper()
	f, db, h := observationHoldFixture(t)
	if source == "journal" {
		if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
			t.Fatal(err)
		}
	}
	if source != "saved" {
		h.Actionable, h.Reason = false, reason
		f.holds.setLive(runID, []model.LiveHold{h})
	}
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	h.Actionable, h.Reason = false, reason
	f.holds.setLive(runID, []model.LiveHold{h})
	if got := readObservation(t, f, task.TaskID); got.Status != "working" {
		t.Fatal("passing refusal completed the hold wait", got.Status)
	}
	requireObservationDeliveries(t, db, task.TaskID, 0)
	f.restart(t)
	h.Actionable, h.Reason = true, ""
	f.holds.setLive(runID, []model.LiveHold{h})
	retained := readObservation(t, f, task.TaskID)
	if retained.Operation != "run_wait" {
		t.Fatal("retained observation lost the original wait operation", retained.Operation)
	}
	requireObservationHold(t, retained, h.Notice())
	requireObservationDeliveries(t, db, task.TaskID, 1)
	next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID})
	if got := readObservation(t, f, next.TaskID); got.Status != "working" {
		t.Fatal("usable hold was delivered twice", got.Status)
	}
}

// Replay the reported usable -> blocked for 2s -> usable order. The request
// inside that interval is synthetic: the report did not include a transcript.
func TestTaskHoldReadinessTwoSecondSequence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, db, h := observationHoldFixture(t)
		start := rvNow()
		since := func() time.Duration { return rvNow().Sub(start) }
		f.c.Now = func() time.Time { return at().Add(since()) }
		f.restart(t)
		if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
			t.Fatal(err)
		}
		who := workerCaller()
		who.CredentialID = "held-observer"
		server := serviceHTTPServer(t, f, apifake.NewAuth(who))
		requests := 0
		_, exchange := latencyExchange(t, server.Handler(), latencyTrace{since, &requests})
		wait := func(after string) apicontract.Task {
			args := apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: after}
			return round3Reply(t, exchange(rvTaskWire("tools/call", map[string]any{"name": "run_wait", "arguments": args})))
		}
		get := func(id string) apicontract.Task {
			return round3Reply(t, exchange(rvTaskWire("tasks/get", map[string]any{"taskId": id})))
		}
		first := wait("")
		requireObservationHold(t, get(first.TaskID), h.HeldNotice)
		<-time.NewTimer(time.Second).C
		blocked := h
		blocked.Actionable, blocked.Reason = false, "run is still finishing"
		f.holds.setLive(runID, []model.LiveHold{blocked})
		<-time.NewTimer(time.Second).C
		next := wait(first.TaskID)
		requireObservationDeliveries(t, db, next.TaskID, 0)
		recovered := make(chan struct{})
		go func() {
			<-time.NewTimer(time.Second).C
			f.holds.setLive(runID, []model.LiveHold{h})
			close(recovered)
		}()
		out := get(next.TaskID)
		<-recovered
		if out.Status == "working" {
			out = get(next.TaskID)
		}
		requireObservationHold(t, out, h.HeldNotice)
		requireObservationDeliveries(t, db, next.TaskID, 1)
		last := wait(next.TaskID)
		if got := get(last.TaskID); got.Status != "working" {
			t.Fatal("unchanged usable hold was delivered again", got.Status)
		}
	})
}

func TestTaskHoldReadinessIsScopedToIdentity(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	other := h
	other.PodUID = "other-pod-uid"
	if err := f.s.Held(t.Context(), other.HeldNotice); err != nil {
		t.Fatal(err)
	}
	h.Actionable, h.Reason = false, "run is still finishing"
	f.holds.setLive(runID, []model.LiveHold{h, other})
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	requireObservationHold(t, readObservation(t, f, task.TaskID), other.HeldNotice)
	requireObservationDeliveries(t, db, task.TaskID, 1)
}

func TestTaskHoldReadinessContinuationUsesRegistrationSnapshot(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	first := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	requireObservationHold(t, readObservation(t, f, first.TaskID), h.HeldNotice)
	reads := 0
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		reads++
		current := h
		if reads == 1 {
			current.Actionable, current.Reason = false, "run is still finishing"
		}
		return []model.LiveHold{current}, nil
	}
	next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: first.TaskID})
	if reads != 1 {
		t.Fatal("continuation re-read registration readiness", reads)
	}
	requireObservationDeliveries(t, db, next.TaskID, 0)
	requireObservationHold(t, readObservation(t, f, next.TaskID), h.HeldNotice)
	if reads != 4 {
		t.Fatal("task read added a live hold lookup", reads)
	}
}

func TestTaskHoldReadinessDeadline(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"live", "journal", "saved"} {
		for _, reason := range []string{"run is still finishing", "starting"} {
			t.Run(source+"/"+reason, func(t *testing.T) {
				t.Parallel()
				f, db, h := observationHoldFixture(t)
				if source == "journal" {
					if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
						t.Fatal(err)
					}
				}
				if source != "saved" {
					h.Actionable, h.Reason = false, reason
					f.holds.setLive(runID, []model.LiveHold{h})
				}
				task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1})
				h.Actionable, h.Reason = false, reason
				f.holds.setLive(runID, []model.LiveHold{h})
				if got := readObservation(t, f, task.TaskID); got.Status != "working" {
					t.Fatal("blocked hold ended before the deadline", got.Status)
				}
				requireObservationDeliveries(t, db, task.TaskID, 0)
				f.offset.Store(int64(time.Second))
				requireObservationHold(t, readObservation(t, f, task.TaskID), h.Notice())
				requireObservationDeliveries(t, db, task.TaskID, 1)
			})
		}
	}
}

func TestTaskHoldReadinessRetainsPendingHistory(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "registration", true: "read"}[late], func(t *testing.T) {
			f, db, h := observationHoldFixture(t)
			h.Actionable, h.Reason = false, "starting"
			rows := []model.LiveHold{h}
			if late {
				rows = nil
			}
			f.holds.setLive(runID, rows)
			task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
			f.holds.setLive(runID, []model.LiveHold{h})
			if got := readObservation(t, f, task.TaskID); got.Status != "working" {
				t.Fatal("pending hold delivered", got.Status)
			}
			requireObservationDeliveries(t, db, task.TaskID, 0)
			f.restart(t)
			f.holds.setLive(runID, nil)
			if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed}); err != nil {
				t.Fatal(err)
			}
			requireObservationHold(t, readObservation(t, f, task.TaskID), h.Notice())
			requireObservationDeliveries(t, db, task.TaskID, 1)
		})
	}
}

func TestTaskHoldReadinessPreservesRefusalsAndCompletion(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"pipeline changed", "secret step follows", "hold expired", "result consumed"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			f, _, h := observationHoldFixture(t)
			h.Actionable, h.Reason = false, reason
			f.holds.setLive(runID, []model.LiveHold{h})
			task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
			requireObservationHold(t, readObservation(t, f, task.TaskID), h.Notice())
			next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID})
			if got := readObservation(t, f, next.TaskID); got.Status != "working" {
				t.Fatal("lasting refusal was delivered again", got.Status)
			}
		})
	}
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "terminal", true: "late terminal"}[late], func(t *testing.T) {
			t.Parallel()
			f, _, h := observationHoldFixture(t)
			if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
				t.Fatal(err)
			}
			h.Actionable, h.Reason = false, "run is still finishing"
			f.holds.setLive(runID, []model.LiveHold{h})
			task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1})
			if late {
				f.offset.Store(int64(2 * time.Second))
			}
			if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed}); err != nil {
				t.Fatal(err)
			}
			out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
			if len(out.HeldNotices) != 1 || out.HoldsDrained == late || out.TimedOut || out.SnapshotNeeded {
				t.Fatal("terminal hold history changed", out)
			}
		})
	}
}

func TestTaskHoldReadinessRepeatedRecoveries(t *testing.T) {
	t.Parallel()
	for _, registration := range []bool{false, true} {
		t.Run(map[bool]string{false: "blocked-during-read", true: "blocked-at-registration"}[registration], func(t *testing.T) {
			t.Parallel()
			checkTaskHoldReadinessRecoveries(t, registration)
		})
	}
}

func checkTaskHoldReadinessRecoveries(t *testing.T, registration bool) {
	t.Helper()
	f, db, h := observationHoldFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	requireObservationHold(t, readObservation(t, f, task.TaskID), h.Notice())
	blocked := h
	blocked.Actionable, blocked.Reason = false, "starting"
	for cycle := 0; cycle < 4; cycle++ {
		if registration {
			f.holds.setLive(runID, []model.LiveHold{blocked})
		}
		task = createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID})
		f.holds.setLive(runID, []model.LiveHold{blocked})
		for i := 0; i < 3; i++ {
			if got := readObservation(t, f, task.TaskID); got.Status != "working" {
				t.Fatal("blocked hold delivered", cycle, got.Status)
			}
		}
		requireObservationDeliveries(t, db, task.TaskID, 0)
		f.holds.setLive(runID, []model.LiveHold{h})
		requireObservationHold(t, readObservation(t, f, task.TaskID), h.Notice())
		requireObservationDeliveries(t, db, task.TaskID, 1)
	}
	task = createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID})
	for i := 0; i < 3; i++ {
		if got := readObservation(t, f, task.TaskID); got.Status != "working" {
			t.Fatal("unchanged hold repeated", got.Status)
		}
	}
}

func TestTaskHeldWaitTakesListCursorAndSkipsOwnResume(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, req service.HoldResumption) error {
		if _, err := req.BeforeResume(ctx); err != nil {
			return err
		}
		return req.BeforeDispatch(ctx)
	}
	ctx := t.Context()
	caller := workerCaller()
	q := apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation}
	call, err := f.s.PrepareRunResume(ctx, caller, q)
	if _, err = execute(ctx, call, err); err != nil {
		t.Fatal(err)
	}
	list, err := f.s.PrepareRunHoldList(ctx, caller, apicontract.RunHoldListArgs{ID: runID})
	page, err := execute(ctx, list, err)
	if err != nil || len(page.HoldEnds) != 1 || page.HoldEndCursor <= 0 {
		t.Fatal(page, err)
	}
	args := apicontract.RunWaitArgs{ID: runID, Until: "held"}
	quiet := createObservation(t, f, "run_wait", args)
	if got := readObservation(t, f, quiet.TaskID); got.Status != "working" {
		t.Error("own resume completed the task", got.Status)
	}
	args.HoldEndCursor = page.HoldEndCursor
	caller.CredentialID = "hold-wait"
	server := serviceHTTPServer(t, f, apifake.NewAuth(caller))
	calls := 0
	_, exchange := latencyExchange(t, server.Handler(), latencyTrace{func() time.Duration { return 0 }, &calls})
	next := round3Reply(t, exchange(rvTaskWire("tools/call", map[string]any{"name": "run_wait", "arguments": args})))
	h.Generation++
	f.holds.setLive(runID, []model.LiveHold{h})
	requireObservationHold(t, readObservation(t, f, next.TaskID), h.HeldNotice)
}
