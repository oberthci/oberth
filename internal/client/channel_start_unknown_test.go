package client

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestChannelFirstStartSkipsOnlyUnknownRun(t *testing.T) {
	bindings := fake.Bindings()
	unknown := firstChannelRun()
	unknown.ID = "invented-unreadable"
	bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Runs: []apicontract.RunRecord{unknown, firstChannelRun()}}}
	bindings.EventsWait.Handler = firstChannelEventHandler(t, true)
	lookup := &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{}
	lookup.Run = func(context.Context) (apicontract.HoldPage, error) {
		inputs, _, _ := lookup.Observed()
		if inputs[len(inputs)-1].ID == "invented-unreadable" {
			return apicontract.HoldPage{Holds: []model.LiveHold{{AvailabilityUnknown: true}, firstChannelRun().Holds[0]}}, nil
		}
		return apicontract.HoldPage{Holds: firstChannelRun().Holds}, nil
	}
	bindings.RunHoldList.Handler = lookup
	b, _ := channelBootstrapBridge(t, bindings)
	var diagnostic bytes.Buffer
	b.config.Diagnostic = &diagnostic
	if err := b.startChannelAtEnd(); err != nil {
		t.Fatal("one unreadable run stopped the channel", err)
	}
	if diagnostic.String() != "Run \"invented-unreadable\": hold observation unavailable; skipped\n" {
		t.Fatal("missing single readable run diagnostic", diagnostic.String())
	}
	if b.channelDisk.cursor != (channelCursor{EventID: 900, Sequence: 1}) || !b.channelDisk.saved {
		t.Fatal("bootstrap did not reserve the current cursor", b.channelDisk.cursor)
	}
	var frame struct{ Params channelNotice }
	if err := json.Unmarshal(bytes.TrimSpace(b.out.(*bytes.Buffer).Bytes()), &frame); err != nil || frame.Params.Meta["run"] != "invented-run" || frame.Params.Meta["event_id"] != "800" {
		t.Fatal("readable hold was not the sole first push", frame, err)
	}
	inputs, _, _ := lookup.Observed()
	if len(inputs) != 2 {
		t.Fatal("bootstrap retried an unreadable run", inputs)
	}
	b.out.(*bytes.Buffer).Reset()
	if err := b.pushEvents(apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{{ID: 901, Kind: "run.finished", RunID: "invented-run"}}, NextAfterID: 901}}); err != nil {
		t.Fatal("channel could not continue after bootstrap", err)
	}
	if b.channelDisk.cursor != (channelCursor{EventID: 901, Sequence: 2}) {
		t.Fatal("standing events did not continue from the boundary", b.channelDisk.cursor)
	}
}

func TestChannelFirstStartPrunedHoldUsesCurrentList(t *testing.T) {
	bindings := fake.Bindings()
	bindings.RunList.Handler = firstChannelRunHandler(t, true)
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: firstChannelRun().Holds}}
	bindings.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 900, PrunedThroughID: 800, Gap: true}}}
	b, cfg := channelBootstrapBridge(t, bindings)
	if err := b.startChannelAtEnd(); err != nil {
		t.Fatal(err)
	}
	var frame struct{ Params channelNotice }
	if err := json.Unmarshal(bytes.TrimSpace(b.out.(*bytes.Buffer).Bytes()), &frame); err != nil || frame.Params.Meta["run"] != "invented-run" || frame.Params.Meta["kind"] != "run.held" || frame.Params.Meta["step"] != "node" || frame.Params.Meta["event_id"] != "900" || frame.Params.Meta["sequence"] != "1" {
		t.Fatal("pruned held event lost the current hold", frame, err)
	}
	b.channelDisk.close()
	disk, err := openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.close()
	if disk.cursor != (channelCursor{EventID: 900, Sequence: 1}) {
		t.Fatal("snapshot delivery did not preserve the current cursor", disk.cursor)
	}
}

func TestChannelHoldSnapshotFiltersUnboundAndEnded(t *testing.T) {
	for _, reason := range []string{"", model.HoldClosedReason, model.HoldReleasedReason} {
		t.Run(reason, func(t *testing.T) {
			run := firstChannelRun()
			run.Holds[0].Reason = reason
			if got := channelHoldSnapshot(run, 900); (len(got) == 1) != (reason == "") {
				t.Fatal("snapshot changed current-hold selection", got)
			}
			run.Holds[0].RunID = "invented-other"
			if got := channelHoldSnapshot(run, 900); len(got) != 0 {
				t.Fatal("snapshot included an unbound hold", got)
			}
		})
	}
}
