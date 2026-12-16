package client

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestChannelInitialHoldHistoryUsesFixedBoundary(t *testing.T) {
	bindings := fake.Bindings()
	bindings.RunList.Handler = firstChannelRunHandler(t, true)
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: firstChannelRun().Holds}}
	data, _ := json.Marshal(firstChannelRun().Holds[0].HeldNotice)
	held := model.AgentEvent{ID: 902, RunID: "invented-run", Kind: "run.held", Data: data}
	events, reads := channelBoundaryHistoryHandler(t, held)
	bindings.EventsWait.Handler = events
	b, _ := channelBootstrapBridge(t, bindings)
	if err := b.startChannelAtEnd(); err != nil {
		t.Fatal(err)
	}
	if *reads != 2 || b.out.(*bytes.Buffer).Len() != 0 || b.channelDisk.cursor != (channelCursor{EventID: 900}) {
		t.Fatal("bootstrap duplicated a later hold or moved past unrelated events", *reads, b.channelDisk.cursor, b.out)
	}
	arrival := model.AgentEvent{ID: 901, Kind: "publication.failed", RunID: "invented-run"}
	if err := b.pushEvents(apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{arrival, held}, NextAfterID: 902}}); err != nil {
		t.Fatal(err)
	}
	if b.channelDisk.cursor != (channelCursor{EventID: 902, Sequence: 2}) || bytes.Count(b.out.(*bytes.Buffer).Bytes(), []byte("\n")) != 2 {
		t.Fatal("standing watch lost the intervening fact or the held event", b.channelDisk.cursor, b.out)
	}
}

func TestChannelSnapshotHoldJournalAdvancesWithoutDuplicate(t *testing.T) {
	for _, change := range []string{"same", "node", "run", "entry", "kind"} {
		t.Run(change, func(t *testing.T) {
			bindings := fake.Bindings()
			bindings.RunList.Handler = firstChannelRunHandler(t, true)
			bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: firstChannelRun().Holds}}
			bindings.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 900}}}
			b, _ := channelBootstrapBridge(t, bindings)
			if err := b.startChannelAtEnd(); err != nil {
				t.Fatal(err)
			}
			b.out.(*bytes.Buffer).Reset()
			h := firstChannelRun().Holds[0].HeldNotice
			kind := "run.held"
			switch change {
			case "node":
				h.NodeID = "other"
			case "run":
				h.RunID = "invented-other"
			case "entry":
				h.HeldSince = h.HeldSince.Add(time.Minute)
			case "kind":
				kind = "run.hold_ended"
			}
			data, _ := json.Marshal(h)
			e := model.AgentEvent{ID: 901, RunID: h.RunID, Kind: kind, Data: data}
			if err := b.pushEvents(apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{e}, NextAfterID: 901}}); err != nil {
				t.Fatal(err)
			}
			want := uint64(2)
			if change == "same" {
				want = 1
			}
			if b.channelDisk.cursor != (channelCursor{EventID: 901, Sequence: want}) || (b.out.(*bytes.Buffer).Len() == 0) != (change == "same") {
				t.Fatal("late journal deduplication changed another hold or lost the cursor", b.channelDisk.cursor, b.out)
			}
			if len(b.channelHolds) != 1 {
				t.Fatal("standing events grew the startup identity set", b.channelHolds)
			}
		})
	}
}

func channelBoundaryHistoryHandler(t *testing.T, held model.AgentEvent) (*fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult], *int) {
	t.Helper()
	events := &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{}
	reads := 0
	events.Run = func(context.Context) (apicontract.EventResult, error) {
		inputs, _, _ := events.Observed()
		q := inputs[len(inputs)-1]
		if !q.Own || !q.Snapshot {
			t.Error("history lost its scope", q)
		}
		if q.AfterID == nil {
			return apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 900}}, nil
		}
		reads++
		switch reads {
		case 1:
			return apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 900, LatestID: 902, HasMore: true}}, nil
		case 2:
			if *q.AfterID != 900 {
				t.Error("history cursor did not advance", q)
			}
			return apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{held}, NextAfterID: 902, LatestID: 9999, HasMore: true}}, nil
		default:
			t.Error("later arrivals extended the bootstrap scan")
			return apicontract.EventResult{}, nil
		}
	}
	return events, &reads
}

func TestChannelZeroCursorHoldWaitsForJournal(t *testing.T) {
	bindings := fake.Bindings()
	bindings.RunList.Handler = firstChannelRunHandler(t, true)
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: firstChannelRun().Holds}}
	bindings.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{}
	b, _ := channelBootstrapBridge(t, bindings)
	if err := b.startChannelAtEnd(); err != nil {
		t.Fatal(err)
	}
	if b.out.(*bytes.Buffer).Len() != 0 || len(b.channelHolds) != 0 {
		t.Fatal("zero-cursor hold was marked as delivered", b.out, b.channelHolds)
	}
	data, _ := json.Marshal(firstChannelRun().Holds[0].HeldNotice)
	event := model.AgentEvent{ID: 1, RunID: "invented-run", Kind: "run.held", Data: data}
	if err := b.pushEvents(apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{event}, NextAfterID: 1}}); err != nil {
		t.Fatal(err)
	}
	if b.channelDisk.cursor != (channelCursor{EventID: 1, Sequence: 1}) || b.out.(*bytes.Buffer).Len() == 0 {
		t.Fatal("first journal event was suppressed", b.channelDisk.cursor, b.out)
	}
}
