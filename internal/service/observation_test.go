package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func createObservation(t *testing.T, f *fixture, name string, args any) apicontract.Task {
	t.Helper()
	f.starter.Start = func(_ context.Context, _ service.StartRequest) (apicontract.Receipt, error) {
		t.Error("observation dispatched CI")
		return apicontract.Receipt{}, nil
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	v, err := f.s.CreateTask(t.Context(), workerCaller(), name, raw)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func readObservation(t *testing.T, f *fixture, id string) apicontract.Task {
	t.Helper()
	v, err := f.s.ReadTask(t.Context(), workerCaller(), id, false)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func observationPayload[T any](t *testing.T, v apicontract.Task) T {
	t.Helper()
	var wire struct {
		Value T `json:"structuredContent"`
	}
	if v.Status != "completed" || json.Unmarshal(v.Result, &wire) != nil {
		t.Fatalf("missing observation result: %+v", v)
	}
	return wire.Value
}

func TestTaskObservation(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed"}); err != nil {
		t.Fatal(err)
	}
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, v.TaskID))
	if out.Run == nil || out.Run.Status != stepmodel.RunFailed || out.TimedOut {
		t.Fatal(out)
	}
	r, err := db.Run(t.Context(), runID)
	if err != nil || r.Status != stepmodel.RunFailed {
		t.Fatal("observation executed CI", r, err)
	}
}

func TestIndependentObservers(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	a := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, TimeoutS: 1})
	b := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, TimeoutS: 30})
	cancelled, err := f.s.ReadTask(t.Context(), workerCaller(), a.TaskID, true)
	if err != nil || a.TaskID == b.TaskID || cancelled.Status != "cancelled" {
		t.Fatal(a, b, cancelled, err)
	}
	if got := readObservation(t, f, b.TaskID); got.Status != "working" {
		t.Fatal(got)
	}
}

func TestTaskHoldPhases(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(fmt.Sprint(terminal), func(t *testing.T) { checkTaskHoldPhase(t, terminal) })
	}
}

func checkTaskHoldPhase(t *testing.T, terminal bool) {
	t.Helper()
	f, _, _, h := realNoticeFixture(t)
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if terminal {
		if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed"}); err != nil {
			t.Fatal(err)
		}
	}
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	first := readObservation(t, f, v.TaskID)
	out := observationPayload[apicontract.WaitResult](t, first)
	if len(out.HeldNotices) != 1 || !reflect.DeepEqual(out.HeldNotices[0], h) || out.HoldsDrained != terminal {
		t.Fatal(out)
	}
	next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: v.TaskID})
	got := readObservation(t, f, next.TaskID)
	if terminal {
		out = observationPayload[apicontract.WaitResult](t, got)
		if len(out.HeldNotices) != 0 || !out.HoldsDrained {
			t.Fatal(out)
		}
	} else if got.Status != "working" {
		t.Fatal("repeated historical hold", got)
	}
}

func TestTaskDeadlineRetention(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprint(late), func(t *testing.T) { checkTaskFinishDeadline(t, late) })
	}
}

func checkTaskFinishDeadline(t *testing.T, late bool) {
	t.Helper()
	f, _, _, _ := realNoticeFixture(t)
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, TimeoutS: 10})
	stamp := 9 * time.Second
	if late {
		stamp = 11 * time.Second
	}
	f.offset.Store(int64(stamp))
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed"}); err != nil {
		t.Fatal(err)
	}
	f.offset.Store(int64(12 * time.Second))
	first := readObservation(t, f, v.TaskID)
	out := observationPayload[apicontract.WaitResult](t, first)
	if out.TimedOut != late {
		t.Fatal("deadline predicate", out)
	}
	f.offset.Store(int64(24 * time.Hour))
	if got := readObservation(t, f, v.TaskID); !bytes.Equal(got.Result, first.Result) || got.TTLMS != first.TTLMS {
		t.Fatal("read extended or rewrote result")
	}
}

func TestTaskEventDeadlineCursor(t *testing.T) {

	f, db, _, h := realNoticeFixture(t)
	q := apicontract.EventsWaitArgs{AfterID: new(int64(0)), RunIDs: []string{runID}, Kinds: []string{"run.held"}, TimeoutS: 10, Limit: 1}
	v := createObservation(t, f, "events_wait", q)
	for i, stamp := range []time.Duration{11 * time.Second, 9 * time.Second} {
		h.PodUID = fmt.Sprint("pod-", i)
		h.HeldSince = at().Add(stamp)
		if err := f.s.Held(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	f.offset.Store(int64(12 * time.Second))
	one := observationPayload[apicontract.EventResult](t, readObservation(t, f, v.TaskID))
	if len(one.Events) != 1 || one.TimedOut || one.Events[0].At != at().Add(11*time.Second) {
		t.Fatal(one)
	}
	q.AfterID = new(one.NextAfterID)
	next := createObservation(t, f, "events_wait", q)
	two := observationPayload[apicontract.EventResult](t, readObservation(t, f, next.TaskID))
	if len(two.Events) != 1 || two.Events[0].ID <= one.Events[0].ID || two.TimedOut {
		t.Fatal(two)
	}
	q.AfterID = new(two.NextAfterID)
	empty := createObservation(t, f, "events_wait", q)
	f.offset.Store(int64(30 * time.Second))
	last := observationPayload[apicontract.EventResult](t, readObservation(t, f, empty.TaskID))
	if !last.TimedOut || len(last.Events) != 0 {
		t.Fatal(last)
	}
	if _, err := db.Run(t.Context(), runID); err != nil {
		t.Fatal(err)
	}
}

func TestTaskRestartAndCancel(t *testing.T) {
	f, _, path, _ := realNoticeFixture(t)
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	f.restart(t)
	if got := readObservation(t, f, v.TaskID); got.Status != "working" {
		t.Fatal(got)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _, _ = f.s.ReadTask(t.Context(), workerCaller(), v.TaskID, true) })
	}
	wg.Wait()
	first := readObservation(t, f, v.TaskID)
	if first.Status != "cancelled" {
		t.Fatal(first)
	}
	if _, err := f.s.ReadTask(t.Context(), adminCaller(), v.TaskID, false); err == nil {
		t.Fatal("cross owner read")
	}
	if path == "" {
		t.Fatal("not a durable database")
	}
}

func TestTaskHoldPruningAndPages(t *testing.T) {
	f, db, _, h := realNoticeFixture(t)
	for i := range 40 {
		h.PodUID = fmt.Sprint("pod-", i)
		if err := f.s.Held(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed"}); err != nil {
		t.Fatal(err)
	}
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	one := observationPayload[apicontract.WaitResult](t, readObservation(t, f, v.TaskID))
	if len(one.HeldNotices) != 32 || one.HoldsDrained {
		t.Fatal(one)
	}
	next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: v.TaskID})
	two := observationPayload[apicontract.WaitResult](t, readObservation(t, f, next.TaskID))
	if len(two.HeldNotices) != 8 || !two.HoldsDrained {
		t.Fatal(two)
	}
	if err := db.RetainEvents(t.Context(), at().Add(time.Hour), at().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	pruned := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, pruned.TaskID))
	if !out.SnapshotNeeded || out.HoldsDrained {
		t.Fatal("zero cursor hid pruning", out)
	}
}

func TestTaskRetainsLastMinuteResultAndSnapshotBoundary(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	f.offset.Store(int64(24*time.Hour - time.Second))
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed, Reason: "step failed"}); err != nil {
		t.Fatal(err)
	}
	f.offset.Store(int64(25*time.Hour - time.Second))
	first := readObservation(t, f, v.TaskID)
	if first.TTLMS != (26*time.Hour - time.Second).Milliseconds() {
		t.Fatal("last-minute result lacks its retrieval hour", first.TTLMS)
	}
	f.offset.Store(int64(25*time.Hour + 30*time.Minute))
	if got := readObservation(t, f, v.TaskID); !bytes.Equal(got.Result, first.Result) || got.TTLMS != first.TTLMS {
		t.Fatal("result changed or read extended retention")
	}
	f.offset.Store(int64(26 * time.Hour))
	if _, err := f.s.ReadTask(t.Context(), workerCaller(), v.TaskID, false); err == nil {
		t.Fatal("absolute expiry was extended")
	}

	f, _, _, h := realNoticeFixture(t)
	snapshot := createObservation(t, f, "events_wait", apicontract.EventsWaitArgs{Snapshot: true, Own: true})
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	page := observationPayload[apicontract.EventResult](t, readObservation(t, f, snapshot.TaskID))
	if len(page.Events) != 0 || page.TimedOut {
		t.Fatal("immediate snapshot moved after registration", page)
	}
	next := createObservation(t, f, "events_wait", apicontract.EventsWaitArgs{AfterID: new(page.NextAfterID), Kinds: []string{"run.held"}})
	continued := observationPayload[apicontract.EventResult](t, readObservation(t, f, next.TaskID))
	if len(continued.Events) != 1 {
		t.Fatal("snapshot lost the concurrent event", continued)
	}
}

func TestTaskExpiredPredecessorReportsIncomplete(t *testing.T) {
	f, _, _, h := realNoticeFixture(t)
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	readObservation(t, f, v.TaskID)
	f.offset.Store(int64(26 * time.Hour))
	next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: v.TaskID})
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, next.TaskID))
	if !out.SnapshotNeeded || out.HoldsDrained {
		t.Fatal("expired predecessor certified completeness", out)
	}
}

func TestTaskIncompleteHistoryDoesNotSpin(t *testing.T) {
	f, db, _, h := realNoticeFixture(t)
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if err := db.RetainEvents(t.Context(), at().Add(time.Second), at().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	first := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 10})
	if got := readObservation(t, f, first.TaskID); got.Status != "working" {
		t.Fatal("pruned history ended a healthy wait", got.Status)
	}
	f.offset.Store(int64(10 * time.Second))
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, first.TaskID))
	if !out.SnapshotNeeded {
		t.Fatal("pruned history was hidden", out)
	}
	next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: first.TaskID})
	if got := readObservation(t, f, next.TaskID); got.Status != "working" {
		t.Fatal("unchanged incomplete history created a completion loop", got)
	}
}
