package service_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestEventSnapshotCarriesOpenHolds(t *testing.T) {
	f := heldFixture(t)
	call, err := f.s.PrepareEventsWait(t.Context(), workerCaller(), apicontract.EventsWaitArgs{Own: true, Snapshot: true})
	if err != nil {
		t.Fatal(err)
	}
	out, err := call(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	var wire struct {
		OpenHolds []model.AgentEvent `json:"open_holds"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil || len(wire.OpenHolds) != 1 || wire.OpenHolds[0].RunID != runID {
		t.Fatalf("snapshot lost open hold: %s (%v)", raw, err)
	}
}

func TestEventTaskSnapshotCarriesOpenHolds(t *testing.T) {
	f, _, _ := observationHoldFixture(t)
	task := createObservation(t, f, "events_wait", apicontract.EventsWaitArgs{Own: true, Snapshot: true})
	out := observationPayload[apicontract.EventResult](t, readObservation(t, f, task.TaskID))
	if len(out.OpenHolds) != 1 || out.OpenHolds[0].RunID != runID {
		t.Fatal("task snapshot lost open hold", out)
	}
}

// A startup snapshot repeats the recorded offer; live answers keep their own clock.
func TestEventSnapshotCarriesTheRecordedNotice(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	n := h.Notice()
	n.HoldDeadline = at().Add(5 * time.Minute)
	if err := f.s.Held(t.Context(), n); err != nil {
		t.Fatal(err)
	}
	out := readOpenHoldSnapshot(t, f, apicontract.EventsWaitArgs{Own: true, Snapshot: true})
	var got model.HeldNotice
	if len(out.OpenHolds) != 1 || json.Unmarshal(out.OpenHolds[0].Data, &got) != nil || !got.HoldDeadline.Equal(n.HoldDeadline) || !got.OpenBy.Equal(n.OpenBy) {
		t.Fatal("snapshot lost the recorded offer", out)
	}
}

func TestEventSnapshotExcludesHoldEndedDuringGap(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	first := readOpenHoldSnapshot(t, f, apicontract.EventsWaitArgs{Own: true, Snapshot: true})
	if len(first.OpenHolds) != 1 {
		t.Fatal(first)
	}
	endHoldAction(t, f, h, "expired")
	// The native cache deliberately retains the old observation.
	f.holds.setLive(runID, []model.LiveHold{h})
	out := readOpenHoldSnapshot(t, f, apicontract.EventsWaitArgs{Own: true, Snapshot: true})
	if len(out.OpenHolds) != 0 {
		t.Fatal("ended hold reoffered after gap", out)
	}
}

func TestEventSnapshotExcludesRunningResume(t *testing.T) {
	f, _, h := endingFixture(t)
	q := apicontract.EventsWaitArgs{Own: true, Snapshot: true}
	if out := readOpenHoldSnapshot(t, f, q); len(out.OpenHolds) != 1 {
		t.Fatal("startup snapshot missed the initial hold", out)
	}
	endHoldAction(t, f, h, "resumed")
	// An observation can still include the step under repair.
	h.Actionable, h.Reason = false, model.HoldResumeRecordedReason
	f.holds.setLive(runID, []model.LiveHold{h})
	for range 2 {
		if out := readOpenHoldSnapshot(t, f, q); len(out.OpenHolds) != 0 || len(out.OpenHoldDeliveries) != 0 {
			t.Fatal("startup snapshot offered a running resume", out)
		}
		f.restart(t)
	}
}

func TestEventSnapshotGrantsNoHoldAuthority(t *testing.T) {
	f := heldFixture(t)
	out := readOpenHoldSnapshot(t, f, apicontract.EventsWaitArgs{Own: true, Snapshot: true})
	if len(out.OpenHolds) != 1 {
		t.Fatal(out)
	}
	var h model.HeldNotice
	if err := json.Unmarshal(out.OpenHolds[0].Data, &h); err != nil {
		t.Fatal(err)
	}
	live := fixtureHold(runID)
	if h.PodUID != live.PodUID || h.Generation != live.Generation || h.FirstCommand != nil {
		t.Fatal("snapshot names another hold or carries a command", h)
	}
	f.store.mu.Lock()
	delete(f.store.Actors, caller().Fingerprint)
	f.store.mu.Unlock()
	if _, err := f.s.PrepareRunHoldClaim(t.Context(), workerCaller(), apicontract.RunHoldClaimArgs{ID: runID, Step: h.Step, HoldGeneration: h.Generation}); err == nil {
		t.Fatal("the facts of a snapshot granted a claim")
	}
}
