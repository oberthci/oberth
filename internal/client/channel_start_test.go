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
	bindings.RunList.Handler = firstChannelRunHandler(t, held)
	bindings.EventsWait.Handler = firstChannelEventHandler(t, held)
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
	return &bridge{client: remote, ctx: t.Context(), backgroundCtx: t.Context(), cancel: func() {}, out: &bytes.Buffer{}, channelDisk: disk}, cfg
}

func firstChannelRunHandler(t *testing.T, held bool) *fake.Handler[apicontract.RunListArgs, apicontract.RunPage] {
	t.Helper()
	holds := &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{}
	holds.Run = func(context.Context) (apicontract.RunPage, error) {
		inputs, _, _ := holds.Observed()
		q := inputs[len(inputs)-1]
		if !q.Own || !q.Held || q.Limit != 100 {
			t.Error("initial hold lookup lost scope", q)
		}
		if !held || q.Before != "" {
			return apicontract.RunPage{}, nil
		}
		run := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "invented-run"}, Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{RunID: "invented-run", NodeID: "node", PodUID: "pod", Generation: 1}, PodName: "pod"}}}
		return apicontract.RunPage{Runs: []apicontract.RunRecord{run}, NextCursor: "invented-run"}, nil
	}

	return holds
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
		if q.AfterID != nil {
			if len(q.RunIDs) != 1 || q.RunIDs[0] != "invented-run" {
				t.Error("hold history lost run scope", q)
			}
			if *q.AfterID == 0 {
				page.NextAfterID, page.HasMore = 400, true
			} else {
				data, _ := json.Marshal(model.HeldNotice{NodeID: "node"})
				page.Events = []model.AgentEvent{{ID: 800, RunID: "invented-run", Kind: "run.held", Data: data}}
			}
		}
		return apicontract.EventResult{EventPage: page}, nil
	}

	return events
}
