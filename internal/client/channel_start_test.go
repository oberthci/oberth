package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestChannelFirstStartPersistsEmptyCursor(t *testing.T) {
	b, cfg := firstChannelBridge(t, false)
	if b.channelDisk.saved {
		t.Fatal("new profile already has a cursor")
	}
	if err := b.startChannelAtEnd(); err != nil {
		t.Fatal(err)
	}
	b.channelDisk.close()
	disk, err := openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.close()
	if !disk.saved || disk.cursor != (channelCursor{}) {
		t.Fatal("empty first start was not saved", disk.cursor)
	}
}

func TestChannelFirstHoldUncertainWriteReservesEnd(t *testing.T) {
	b, cfg := firstChannelBridge(t, true)
	b.out = shortBridgeOutput{}
	if err := b.startChannelAtEnd(); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal("missing uncertain delivery", err)
	}
	b.channelDisk.close()
	disk, err := openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.close()
	if disk.cursor.EventID != 900 || disk.cursor.Sequence != 1 {
		t.Fatal("restart could replay skipped history", disk.cursor)
	}
}

func firstChannelBridge(t *testing.T, held bool) (*bridge, BridgeConfig) {
	t.Helper()
	bindings := fake.Bindings()
	bindings.EventsWait.Handler = firstChannelEventHandler(t, held)
	if held {
		bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: firstChannelRun().Holds}}
	}
	return channelBootstrapBridge(t, bindings)
}

func channelBootstrapBridge(t *testing.T, bindings apicontract.Bindings) (*bridge, BridgeConfig) {
	t.Helper()
	cfg := bridgeProfile(t, streamingTransport(server(t, bindings)))
	remote, err := bridgeClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	disk, err := openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(disk.close)
	return &bridge{config: cfg, client: remote, ctx: t.Context(), backgroundCtx: t.Context(), cancel: func() {}, out: &bytes.Buffer{}, channelDisk: disk}, cfg
}

func firstChannelRun() apicontract.RunRecord {
	return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "invented-run"}, Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{RunID: "invented-run", NodeID: "node", PodUID: "pod", Generation: 1}, PodName: "pod"}}}
}

func firstChannelEventHandler(t *testing.T, held bool) *fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult] {
	t.Helper()
	events := &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{}
	events.Run = func(context.Context) (apicontract.EventResult, error) {
		inputs, _, _ := events.Observed()
		q := inputs[len(inputs)-1]
		if !q.Own || !q.Snapshot {
			t.Error("bootstrap became a standing or unscoped read", q)
		}
		page := model.EventPage{}
		if held {
			page.NextAfterID = 900
		}
		out := apicontract.EventResult{EventPage: page}
		if held && q.AfterID == nil {
			out.OpenHolds = []model.AgentEvent{snapshotChannelHold(900, false)}
		}
		return out, nil
	}

	return events
}

func snapshotChannelHold(end int64, unknown bool) model.AgentEvent {
	h := firstChannelRun().Holds[0]
	h.AvailabilityUnknown = unknown
	data, _ := json.Marshal(h)
	return model.AgentEvent{ID: end, Kind: "run.held", RunID: h.RunID, Data: data}
}

func TestChannelStartUsesOnlyServerSnapshot(t *testing.T) {
	for _, end := range []int64{0, 900} {
		bindings := fake.Bindings()
		events := &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{NextAfterID: end}, OpenHolds: []model.AgentEvent{snapshotChannelHold(end, false)}}}
		bindings.EventsWait.Handler = events
		runs := &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{PrepareError: errors.New("no run lookup")}
		holds := &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{PrepareError: errors.New("no hold lookup")}
		bindings.RunList.Handler, bindings.RunHoldList.Handler = runs, holds
		b, _ := channelBootstrapBridge(t, bindings)
		if err := b.startChannelAtEnd(); err != nil {
			t.Fatal(err)
		}
		if notices := channelNotices(t, b); len(notices) != 1 || notices[0].Meta["kind"] != "run.held" {
			t.Fatal("snapshot lost hold", notices)
		}
		inputs, _, _ := events.Observed()
		r, _, _ := runs.Observed()
		h, _, _ := holds.Observed()
		if len(inputs) != 1 || len(r) != 0 || len(h) != 0 {
			t.Fatal("startup reconstructed holds", inputs, r, h)
		}
	}
}
