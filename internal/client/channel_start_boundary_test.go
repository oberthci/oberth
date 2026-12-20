package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestChannelSnapshotHoldJournalAdvancesWithoutDuplicate(t *testing.T) {
	for _, change := range []string{"same", "entry-time", "node", "run", "pod", "generation", "kind", "failed-snapshot"} {
		t.Run(change, func(t *testing.T) {
			checkSnapshotHoldJournal(t, change)
		})
	}
}

func checkSnapshotHoldJournal(t *testing.T, change string) {
	t.Helper()
	failed := change == "failed-snapshot"
	b := snapshotJournalBridge(t, failed)
	e := lateHoldEvent(change)
	if err := b.pushEvents(apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{e}, NextAfterID: e.ID}}); err != nil {
		t.Fatal(err)
	}
	same := change == "same" || change == "entry-time"
	want := uint64(2)
	if same {
		want = 1
	}
	if b.channelDisk.cursor != (channelCursor{EventID: e.ID, Sequence: want}) || (b.out.(*bytes.Buffer).Len() == 0) != same {
		t.Fatal("late journal deduplication changed another hold or lost the cursor", b.channelDisk.cursor, b.out)
	}
	var receipts []apicontract.ChannelHoldReceipt
	if change != "kind" {
		receipts = []apicontract.ChannelHoldReceipt{{ID: e.ID, RunID: e.RunID}}
	}
	if !slices.Equal(b.channelDisk.receipts, receipts) {
		t.Fatal("journal entry recorded the wrong receipt", b.channelDisk.receipts)
	}
	if (len(b.channelHolds) == 0) != failed || len(b.channelHolds) > 1 {
		t.Fatal("standing events grew the startup identity set", b.channelHolds)
	}
}

func snapshotJournalBridge(t *testing.T, failed bool) *bridge {
	t.Helper()
	bindings := fake.Bindings()
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: firstChannelRun().Holds}}
	bindings.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 900}, OpenHolds: []model.AgentEvent{snapshotChannelHold(900, false)}}}
	b, _ := channelBootstrapBridge(t, bindings)
	if failed {
		b.out = shortBridgeOutput{}
	}
	err := b.startChannelAtEnd()
	if failed && !errors.Is(err, io.ErrShortWrite) || !failed && err != nil {
		t.Fatal("snapshot write result", err)
	}
	if len(b.channelDisk.receipts) != 0 {
		t.Fatal("snapshot boundary identified a journal event", b.channelDisk.receipts)
	}
	b.out = &bytes.Buffer{}
	return b
}

func lateHoldEvent(change string) model.AgentEvent {
	h := firstChannelRun().Holds[0].HeldNotice
	kind := "run.held"
	switch change {
	case "node":
		h.NodeID = "other"
	case "run":
		h.RunID = "invented-other"
	case "pod":
		h.PodUID = "other"
	case "generation":
		h.Generation++
	case "entry-time":
		h.HeldSince = h.HeldSince.Add(time.Minute)
	case "kind":
		kind = "run.hold_ended"
	}
	data, _ := json.Marshal(h)
	return model.AgentEvent{ID: 901, RunID: h.RunID, Kind: kind, Data: data}
}

// A step that fails again after its resume is a new hold in the same Pod. Its
// entry time can be the one of the first hold.
func TestChannelReportsSecondHoldAfterItsSnapshot(t *testing.T) {
	b := snapshotJournalBridge(t, false)
	first, second := lateHoldEvent("same"), lateHoldEvent("generation")
	second.ID = 905
	if err := b.pushEvents(apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{first, second}, NextAfterID: 905}}); err != nil {
		t.Fatal(err)
	}
	facts := channelNotices(t, b)
	if len(facts) != 1 || facts[0].Meta["event_id"] != "905" || facts[0].Meta["hold_generation"] != "2" || facts[0].Meta["result"] != "resumed, failed" {
		t.Fatal("the second hold was not pushed once", facts)
	}
}

// An older server sends no generation. Then repeating a hold is safer than losing one.
func TestChannelRepeatsHoldWithoutGeneration(t *testing.T) {
	if _, ok := channelHeldIdentity(model.AgentEvent{ID: 1, Kind: "run.held", RunID: "invented-run", Data: json.RawMessage(`{"step":"check","node_id":"node"}`)}); ok {
		t.Fatal("a hold without a generation got an identity")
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
