package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldTaskWatcherSurvivesServiceRestart(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	h.RemainingMS, h.OpenBy = 1200000, at().Add(20*time.Minute)
	f.holds.setLive(runID, []model.LiveHold{h})
	raw, _ := json.Marshal(apicontract.RunWaitArgs{ID: runID, Until: "held"})
	task, err := f.s.CreateTask(t.Context(), holdWorker(), "run_wait", raw)
	if err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	page := participationPage(t, t.Context(), f)
	if page.Holds[0].HoldReason != "held; agent waiting; ends 12:20 UTC" {
		t.Fatal(page)
	}
	if _, err = f.s.ReadTask(t.Context(), holdWorker(), task.TaskID, true); err != nil {
		t.Fatal(err)
	}
	page = participationPage(t, t.Context(), f)
	if !strings.Contains(page.Holds[0].HoldReason, "no agent waiting") {
		t.Fatal(page)
	}
	rows, err := db.ActiveHoldObservations(t.Context(), f.c.Now())
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestHoldEndReceiptRetainsItsFirstTimestamp(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	h.State = "expired"
	h.Actionable = false
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	filter := stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, Limit: 20, InitialHistory: true}
	before, err := db.Events(t.Context(), filter)
	if err != nil || len(before.Events) != 1 {
		t.Fatal(before, err)
	}
	f.offset.Store(int64(2 * time.Minute))
	if err = f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal("later observation changed immutable receipt", err)
	}
	after, err := db.Events(t.Context(), filter)
	if err != nil || len(after.Events) != 1 || after.Events[0].ID != before.Events[0].ID || !bytes.Equal(after.Events[0].Data, before.Events[0].Data) {
		t.Fatal(before, after, err)
	}
}

func TestHoldEndTaskContinuationIsOneEntry(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	first := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	requireObservationHold(t, readObservation(t, f, first.TaskID), h.HeldNotice)
	second := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: first.TaskID})
	if got := readObservation(t, f, second.TaskID); got.Status != "working" {
		t.Fatal(got)
	}
	h.State = "expired"
	h.Actionable = false
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	f.holds.setLive(runID, nil)
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, second.TaskID))
	if len(out.HoldEnds) != 1 || out.HoldEnds[0].Outcome != "expired" || out.HoldEnds[0].Step != "build" {
		t.Fatal(out)
	}
	third := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: second.TaskID})
	if got := readObservation(t, f, third.TaskID); got.Status != "working" {
		t.Fatal("end entry repeated", got)
	}
	f.offset.Store(int64(24 * time.Hour))
	if rows, err := f.c.Events.(stateport.ObservationStore).ActiveHoldObservations(t.Context(), f.c.Now()); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

// The native observer asks at hold time whether an agent waits; the answer
// follows the same watchers as the hold reason (#2618).
func TestHoldListenedFollowsWaitingAgents(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	f.holds.setLive(runID, []model.LiveHold{h})
	listened := func() bool {
		t.Helper()
		ok, err := f.s.HoldListened(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if listened() {
		t.Fatal("an agent was found waiting before any wait")
	}
	raw, _ := json.Marshal(apicontract.RunWaitArgs{ID: runID, Until: "held"})
	session := stateport.WithHoldParticipant(t.Context(), model.HoldParticipant{Session: "lane-session"})
	task, err := f.s.CreateTask(session, holdWorker(), "run_wait", raw)
	if err != nil {
		t.Fatal(err)
	}
	if !listened() {
		t.Fatal("a waiting agent was not found")
	}
	// The observer passes the server's session ends: a wait left by a session
	// that ended does not pause the run.
	ended := stateport.WithSessionEnds(t.Context(), holdSessionEnd(f.c.Now()))
	if ok, err := f.s.HoldListened(ended, runID); err != nil || ok {
		t.Fatal("a wait of an ended session counts as listening", ok, err)
	}
	if _, err = f.s.ReadTask(t.Context(), holdWorker(), task.TaskID, true); err != nil {
		t.Fatal(err)
	}
	if listened() {
		t.Fatal("an ended wait still counts as listening")
	}
}

func TestHoldListenerMatchesOpeningDelivery(t *testing.T) {
	for _, tc := range []struct {
		kind       model.EventKind
		otherOwner bool
		want       bool
	}{
		{model.EventRunHeld, false, true},
		{model.EventRunHoldEnded, false, false},
		{model.EventRunFinished, false, false},
		{model.EventRunHeld, true, false},
	} {
		f, _, h := observationHoldFixture(t)
		c := holdWorker()
		if tc.otherOwner {
			c.Actor = admin()
		}
		args := apicontract.EventsWaitArgs{Kinds: []string{string(tc.kind)}, Own: tc.otherOwner}
		if !tc.otherOwner {
			args.RunIDs = []string{runID}
		}
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		task, err := f.s.CreateTask(t.Context(), c, "events_wait", raw)
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.s.HoldListened(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.s.Held(t.Context(), h.Notice()); err != nil {
			t.Fatal(err)
		}
		result, err := f.s.ReadTask(t.Context(), c, task.TaskID, false)
		if err != nil || got != tc.want || (result.Status == "completed") != tc.want {
			t.Errorf("wait %s, other owner %t: listener %t, task %s, want delivery %t: %v", tc.kind, tc.otherOwner, got, result.Status, tc.want, err)
		}
	}
}

type claimAuthorityCase struct {
	name, owner                string
	defaultAssist, admin, want bool
}

func TestHoldListenerRequiresClaimAuthority(t *testing.T) {
	for _, tc := range []claimAuthorityCase{
		{"default pusher", "worker", true, false, true},
		{"default administrator", "other-pusher", true, true, true},
		{"default observer", "other-pusher", true, false, false},
		{"explicit opt-in observer", "other-pusher", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) { checkHoldListenerClaimAuthority(t, tc) })
	}
}

func checkHoldListenerClaimAuthority(t *testing.T, tc claimAuthorityCase) {
	t.Helper()
	f, db, h := observationHoldFixture(t)
	f.c.Runs = watchOriginRuns{RunStore: db, owner: tc.owner, defaultAssist: tc.defaultAssist}
	f.restart(t)
	c := holdWorker()
	if tc.admin {
		c.Actor = admin()
	}
	raw, err := json.Marshal(apicontract.EventsWaitArgs{Kinds: []string{string(model.EventRunHeld)}, RunIDs: []string{runID}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := f.s.CreateTask(t.Context(), c, "events_wait", raw)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.s.HoldListened(t.Context(), runID)
	if err != nil || got != tc.want {
		t.Errorf("pause listener = %t, want %t: %v", got, tc.want, err)
	}
	if err = f.s.Held(t.Context(), h.Notice()); err != nil {
		t.Fatal(err)
	}
	result, err := f.s.ReadTask(t.Context(), c, task.TaskID, false)
	if err != nil || result.Status != "completed" {
		t.Fatal("authorized observation lost its event", result, err)
	}
	checkLiveHoldListenerAuthority(t, f, c, tc.want)
}

func checkLiveHoldListenerAuthority(t *testing.T, f *fixture, c apicontract.Caller, want bool) {
	t.Helper()
	db := f.c.Events
	read, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.c.Events = eventHook{EventStore: db, read: func(ctx context.Context, q stateport.EventFilter) (model.EventPage, error) {
		once.Do(func() { close(read) })
		select {
		case <-ctx.Done():
			return model.EventPage{}, ctx.Err()
		case <-proceed:
			return db.Events(ctx, q)
		}
	}}
	f.restart(t)
	args := apicontract.EventsWaitArgs{AfterID: new(int64), Kinds: []string{string(model.EventRunHeld)}, RunIDs: []string{runID}}
	call, err := f.s.PrepareEventsWait(t.Context(), c, args)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan liveEventReply, 1)
	go func() {
		result, err := call(ctx)
		finished <- liveEventReply{result, err}
	}()
	select {
	case <-read:
	case result := <-finished:
		t.Fatal("live wait returned before registering", result)
	}
	got, err := f.s.HoldListened(t.Context(), runID)
	if err != nil || got != want {
		t.Errorf("live pause listener = %t, want %t: %v", got, want, err)
	}
	close(proceed)
	if got := <-finished; got.err != nil || len(got.result.Events) != 1 {
		t.Fatal("live observer lost its event", got)
	}
}

type watchOriginRuns struct {
	service.RunStore
	owner         string
	defaultAssist bool
}

func (s watchOriginRuns) Run(ctx context.Context, id string) (stateport.Run, error) {
	r, err := s.RunStore.Run(ctx, id)
	r.Origin.Actor, r.Origin.AssistDefault = s.owner, s.defaultAssist
	return r, err
}
