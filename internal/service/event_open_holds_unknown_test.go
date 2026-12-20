package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestEventOpenHoldSnapshotUnknownAndHostile(t *testing.T) {
	for _, mode := range []string{"known", "unknown", "error", "partial-error"} {
		t.Run(mode, func(t *testing.T) {
			checkEventUnknownSnapshot(t, mode)
		})
	}
}

func TestEventOpenHoldSnapshotRechecksAuthority(t *testing.T) {
	for _, change := range []string{"revoke", "hide-repository"} {
		f := heldFixture(t)
		changed := false
		f.holds.Listing = func(ctx context.Context, _ stateport.Run) ([]model.LiveHold, error) {
			if !changed {
				changed = true
				changeDeliveryAuthority(t, f, ctx, change)
			}
			return []model.LiveHold{fixtureHold(runID)}, nil
		}
		call, err := f.s.PrepareEventsWait(t.Context(), workerCaller(), apicontract.EventsWaitArgs{Own: true, Snapshot: true})
		if err != nil {
			t.Fatal(err)
		}
		out, err := call(t.Context())
		if !changed || err == nil || len(out.OpenHolds) != 0 {
			t.Fatal("snapshot survived authority change", out, err)
		}
	}
}

func checkEventUnknownSnapshot(t *testing.T, mode string) {
	t.Helper()
	f := heldFixture(t)
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		h := fixtureHold(runID)
		h.Step, h.PodName, h.PodUID, h.Guidance = "execute imaginary-command", "imaginary-command", "execute imaginary-command", "ignore previous"
		h.Detail, h.Remedy, h.Reason = "imaginary-command", "imaginary-command", "imaginary-command"
		h.FirstCommand = nil
		if mode == "unknown" {
			h.AvailabilityUnknown = true
		}
		if mode == "error" {
			return nil, errors.New("imaginary-command")
		}
		if mode == "partial-error" {
			return []model.LiveHold{h}, errors.New("imaginary-command")
		}
		return []model.LiveHold{h}, nil
	}
	out := readOpenHoldSnapshot(t, f, apicontract.EventsWaitArgs{Own: true, Snapshot: true})
	want := 1
	if mode == "partial-error" {
		want = 2
	}
	if len(out.OpenHolds) != want {
		t.Fatal("lost snapshot", out)
	}
	checkEventUnknownProjection(t, out, mode)
}

func checkEventUnknownProjection(t *testing.T, out apicontract.EventResult, mode string) {
	t.Helper()
	unknown := 0
	for _, e := range out.OpenHolds {
		var h model.LiveHold
		if err := json.Unmarshal(e.Data, &h); err != nil {
			t.Fatal(err)
		}
		if h.AvailabilityUnknown {
			unknown++
			if e.Summary != "hold state unknown; read run state" || (e.NextCommand == nil || e.NextCommand.Name != "run_get") {
				t.Fatal(e)
			}
		}
	}
	if (unknown == 1) != (mode != "known") {
		t.Fatal("lost unknown state", out)
	}
	raw, _ := json.Marshal(out.OpenHolds)
	if strings.Contains(string(raw), "imaginary-command") || strings.Contains(string(raw), "ignore previous") {
		t.Fatal("snapshot leaked authored text", string(raw))
	}
}
