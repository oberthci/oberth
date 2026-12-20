package service_test

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/store"
)

func TestTaskWaitOmitsRecordedResumeWithoutLiveHold(t *testing.T) {
	f, _, h := recordedResumeWithoutReply(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	if got := readObservation(t, f, task.TaskID); got.Status != "working" {
		t.Fatal("journal offered the recorded resume again", got.Status, string(got.Result))
	}
	f.holds.setLive(runID, []model.LiveHold{h})
	requireObservationHold(t, readObservation(t, f, task.TaskID), h.HeldNotice)
}

func TestCompletedTaskDoesNotReplayActionableNoticeAfterResume(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	h.RemainingMS = 1200000
	f.holds.setLive(runID, []model.LiveHold{h})
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	requireObservationHold(t, readObservation(t, f, task.TaskID), h.HeldNotice)
	dispatchLostHoldResume(t, f, h)
	f.holds.setLive(runID, nil)
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
	if len(out.HeldNotices) != 1 || !out.HeldNotices[0].Blocked() || !out.HeldNotices[0].OpenBy.IsZero() {
		t.Fatal("completed Task replayed its stale hold as actionable", out.HeldNotices)
	}
}

func TestBlockingWaitOmitsRecordedResumeWithEndCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _, h := recordedResumeWithoutReply(t)
		q := apicontract.RunWaitArgs{ID: runID, Until: "held", HoldEndCursor: 1, TimeoutS: 1}
		if out := readSiblingWait(t, f, holdWorker(), q); out.HasHoldNotice() || !out.TimedOut {
			t.Fatal("blocking wait offered the recorded resume again", out)
		}
		f.holds.setLive(runID, []model.LiveHold{h})
		if out := readSiblingWait(t, f, holdWorker(), q); len(out.HeldNotices) != 1 || !out.HeldNotices[0].Actionable {
			t.Fatal("blocking wait omitted the verified live hold", out)
		}
	})
}

func TestChannelJournalOmitsActionForRecordedResume(t *testing.T) {
	f, _, live := recordedResumeWithoutReply(t)
	h := readChannelHoldJournal(t, f)
	if !h.Blocked() || !h.OpenBy.IsZero() {
		t.Fatal("channel journal presented an old opening", h)
	}
	live.OpenBy = live.OpenBy.Add(time.Minute)
	f.holds.setLive(runID, []model.LiveHold{live})
	if h = readChannelHoldJournal(t, f); !h.Actionable || !h.OpenBy.Equal(live.OpenBy) {
		t.Fatal("channel journal missed the verified opening", h)
	}
}

func readChannelHoldJournal(t *testing.T, f *fixture) model.HeldNotice {
	t.Helper()
	q := apicontract.EventsWaitArgs{Own: true, Snapshot: true, AfterID: new(int64(0)), Kinds: []string{"run.held"}}
	call, err := f.s.PrepareEventsWait(t.Context(), holdWorker(), q)
	out, err := execute(t.Context(), call, err)
	if err != nil || len(out.Events) != 1 {
		t.Fatal("missing journal notice for channel", out, err)
	}
	var h model.HeldNotice
	if err := json.Unmarshal(out.Events[0].Data, &h); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestHoldListOmitsRecordedResumeWithoutLiveHold(t *testing.T) {
	f, _, h := recordedResumeWithoutReply(t)
	if out := participationPage(t, t.Context(), f); len(out.Holds) != 0 {
		t.Fatal("hold list offered the recorded resume again", out)
	}
	f.holds.setLive(runID, []model.LiveHold{h})
	if out := participationPage(t, t.Context(), f); len(out.Holds) != 1 || !out.Holds[0].Actionable {
		t.Fatal("hold list omitted the verified live hold", out)
	}
}

func TestRunningResumeIsListedButNotOffered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _, h := recordedResumeWithoutReply(t)
		h.Actionable, h.Reason = false, model.HoldResumeRecordedReason
		f.holds.setLive(runID, []model.LiveHold{h})
		if out := participationPage(t, t.Context(), f); len(out.Holds) != 1 || out.Holds[0].Actionable || out.Holds[0].Reason != h.Reason {
			t.Fatal("hold list lost the step under repair", out)
		}
		task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
		if got := readObservation(t, f, task.TaskID); got.Status != "working" {
			t.Fatal("Task wait returned a hold under repair", got.Status, string(got.Result))
		}
		q := apicontract.RunWaitArgs{ID: runID, Until: "held", HoldEndCursor: 1, TimeoutS: 1}
		if out := readSiblingWait(t, f, holdWorker(), q); out.HasHoldNotice() || !out.TimedOut {
			t.Fatal("blocking wait returned a hold under repair", out)
		}
	})
}

func TestObservedRerunClearsUnknownWhileCycleOpen(t *testing.T) {
	f, db, h := recordedResumeWithoutReply(t)
	h.State, h.Actionable = "rerunning", false
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	r, err := db.Run(t.Context(), runID)
	if err != nil || len(r.Assistance.Cycles) != 1 {
		t.Fatal("missing cycle", r.Assistance, err)
	}
	c := r.Assistance.Cycles[0]
	if c.Cause != "" || c.Outcome != "open" || c.FinishedAt != nil {
		t.Fatal("visible attempt retained uncertainty or closed its cycle", c)
	}
	out := participationPage(t, t.Context(), f)
	if len(out.HoldEnds) != 0 {
		t.Fatal("a running rerun ended its hold", out.HoldEnds)
	}
}

func recordedResumeWithoutReply(t *testing.T) (*fixture, *store.Store, model.LiveHold) {
	t.Helper()
	f, db, h := observationHoldFixture(t)
	h.RemainingMS = 1200000
	f.holds.setLive(runID, []model.LiveHold{h})
	if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
		t.Fatal(err)
	}
	dispatchLostHoldResume(t, f, h)
	f.holds.setLive(runID, nil)
	return f, db, h
}
