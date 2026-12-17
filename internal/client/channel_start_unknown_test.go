package client

import (
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestChannelUnknownSnapshotKeepsRunning(t *testing.T) {
	for _, restart := range []bool{false, true} {
		bindings := fake.Bindings()
		events := &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 900}, OpenHolds: []model.AgentEvent{snapshotChannelHold(900, true), snapshotChannelHold(900, false)}}}
		bindings.EventsWait.Handler = events
		b, _ := channelBootstrapBridge(t, bindings)
		if restart {
			if err := b.channelDisk.save(channelCursor{EventID: 600, Sequence: 7}); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.startChannelAtEnd(); err != nil {
			t.Fatal(err)
		}
		notices := channelNotices(t, b)
		if len(notices) != 2 || notices[0].Content != "hold state unknown; read run state" || notices[0].Meta["next_command"] != `run_get {"id":"invented-run"}` || notices[1].Meta["kind"] != "run.held" {
			t.Fatal("unknown hold stopped or duplicated snapshot", notices)
		}
		if err := b.pushEvents(apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 901, Events: []model.AgentEvent{{ID: 901, Kind: "publication.failed", RunID: "invented-run"}}}}); err != nil {
			t.Fatal(err)
		}
		if notices := channelNotices(t, b); len(notices) != 1 || notices[0].Meta["kind"] != "publication.failed" {
			t.Fatal("channel stopped after unknown hold", notices)
		}
	}
}

func TestChannelFirstStartPrunedHoldUsesServerSnapshot(t *testing.T) {
	bindings := fake.Bindings()
	bindings.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 900, PrunedThroughID: 800, Gap: true}, OpenHolds: []model.AgentEvent{snapshotChannelHold(900, false)}}}
	b, _ := channelBootstrapBridge(t, bindings)
	if err := b.startChannelAtEnd(); err != nil {
		t.Fatal(err)
	}
	if notices := channelNotices(t, b); len(notices) != 1 || notices[0].Meta["event_id"] != "900" || b.channelDisk.cursor != (channelCursor{EventID: 900, Sequence: 1}) {
		t.Fatal("pruning lost open hold", notices, b.channelDisk.cursor)
	}
}
