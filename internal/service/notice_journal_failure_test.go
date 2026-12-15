package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type unavailableNoticeJournal struct {
	service.EventStore
	err error
}

func (s unavailableNoticeJournal) Events(context.Context, stateport.EventFilter) (model.EventPage, error) {
	return model.EventPage{}, s.err
}

func TestNoticeJournalFailureKeepsLiveReads(t *testing.T) {
	for _, kind := range []string{"list", "wait"} {
		t.Run(kind, func(t *testing.T) {
			f, _, hold := observationHoldFixture(t)
			other := hold
			other.NodeID, other.PodUID = "other-node", "other-pod"
			other.FirstCommand, other.PatchOnly = "", true
			f.holds.setLive(runID, []model.LiveHold{hold, other})
			failure := errors.New("notice journal unavailable")
			f.c.Events = unavailableNoticeJournal{EventStore: f.c.Events, err: failure}
			var logged error
			f.c.OnError = func(err error) { logged = err }
			f.restart(t)
			notices := readLiveNotices(t, f, kind)
			if len(notices) != 2 || notices[0] != hold.HeldNotice {
				t.Fatal("journal failure lost live notice", notices)
			}
			if notices[1].FirstCommand != hold.FirstCommand || !notices[1].PatchOnly {
				t.Fatal("journal failure lost another hold's pickup or capability", notices[1])
			}
			if !errors.Is(logged, failure) {
				t.Fatal("journal failure was not reported", logged)
			}
		})
	}
}

func readLiveNotices(t *testing.T, f *fixture, kind string) []model.HeldNotice {
	t.Helper()
	if kind == "wait" {
		call, err := f.s.PrepareRunWait(t.Context(), workerCaller(), apicontract.RunWaitArgs{ID: runID, Until: "held"})
		out, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		return out.HeldNotices
	}
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	out, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	notices := make([]model.HeldNotice, len(out.Holds))
	for i := range out.Holds {
		notices[i] = out.Holds[i].HeldNotice
	}
	return notices
}

func TestNoticeBlockingWaitCarriesClocksAndPickup(t *testing.T) {
	f, _, hold := observationHoldFixture(t)
	notices := readLiveNotices(t, f, "wait")
	if len(notices) != 1 || notices[0] != hold.HeldNotice {
		t.Fatal("blocking held wait lost notice fields", notices)
	}
}
