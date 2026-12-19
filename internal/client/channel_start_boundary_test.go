package client

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestChannelSnapshotHoldJournalAdvancesWithoutDuplicate(t *testing.T) {
	for _, change := range []string{"same", "node", "run", "entry", "kind"} {
		t.Run(change, func(t *testing.T) {
			bindings := fake.Bindings()
			bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: firstChannelRun().Holds}}
			bindings.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 900}, OpenHolds: []model.AgentEvent{snapshotChannelHold(900, false)}}}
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

func TestChannelHoldReceiptsSurviveRestart(t *testing.T) {
	b, cfg := channelBootstrapBridge(t, fake.Bindings())
	hold := snapshotChannelHold(7, false)
	if err := b.pushChannelFact(hold, true); err != nil {
		t.Fatal(err)
	}
	b.channelDisk.close()
	disk, err := openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.close()
	if len(disk.receipts) != 1 || disk.receipts[0].ID != hold.ID || disk.receipts[0].RunID != hold.RunID {
		t.Fatal("successful push lost its delivery receipt", disk.receipts)
	}
}
