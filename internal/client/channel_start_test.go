package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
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
		return apicontract.RunPage{Runs: []apicontract.RunRecord{firstChannelRun()}, NextCursor: "invented-run"}, nil
	}

	return holds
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

func TestChannelInitialHoldMatchesLiveEntry(t *testing.T) {
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: "invented-run", NodeID: "node", PodUID: "pod", Generation: 1, HeldSince: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}, PodName: "pod"}
	data, _ := json.Marshal(h.HeldNotice)
	e := model.AgentEvent{ID: 1, Kind: "run.held", RunID: h.RunID, Data: data}
	for _, reason := range []string{"", model.HoldClosedReason, model.HoldReleasedReason} {
		h.Reason = reason
		run := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: h.RunID}, Holds: []model.LiveHold{h}}
		if got := currentChannelHold(run, e); (got != "") != (reason == "") {
			t.Fatal("closed hold delivered or open hold lost", reason, got)
		}
		run.Holds[0].HeldSince = h.HeldSince.Add(-time.Hour)
		if currentChannelHold(run, e) != "" {
			t.Fatal("older hold on the same node matched current entry")
		}
	}
}

func TestChannelInitialHoldEmptyObservation(t *testing.T) {
	for _, reason := range []string{model.HoldReleasedReason, model.AssistanceHoldUnknown} {
		t.Run(reason, func(t *testing.T) {
			bindings := fake.Bindings()
			bindings.EventsWait.Handler = firstChannelEventHandler(t, true)
			listed := apicontract.HoldPage{}
			if reason == model.AssistanceHoldUnknown {
				listed.Holds = []model.LiveHold{{AvailabilityUnknown: true}}
			}
			bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: listed}
			b, _ := channelBootstrapBridge(t, bindings)
			run := firstChannelRun()
			run.Held, run.DisplayReason = true, stepmodel.ReasonHeld
			facts, err := b.channelHeldEvents(run, 900)
			if reason == model.AssistanceHoldUnknown {
				var problem *publicerr.Error
				if !errors.As(err, &problem) || problem.Code() != publicerr.Unavailable {
					t.Fatal("unresolved observation did not return a transient refusal", err)
				}
			} else if err != nil {
				t.Fatal("known released hold prevented bootstrap", err)
			}
			if len(facts) != 0 {
				t.Fatal("empty observation replayed a historical hold", facts)
			}
		})
	}
}

func TestChannelInitialHoldUsesCompleteObservation(t *testing.T) {
	b, _ := firstChannelBridge(t, true)
	run := apicontract.RunRecord{Held: true, RunSummary: stepmodel.RunSummary{ID: "invented-run"}}
	facts, err := b.channelHeldEvents(run, 900)
	if err != nil || len(facts) != 1 || facts[0].ID != 800 {
		t.Fatal("complete observation did not replace the earlier run projection", facts, err)
	}
}

func TestChannelFirstStartHoldLookupFailure(t *testing.T) {
	bindings := fake.Bindings()
	bindings.RunList.Handler = firstChannelRunHandler(t, true)
	bindings.EventsWait.Handler = firstChannelEventHandler(t, true)
	want := publicerr.New(publicerr.Unavailable, "Native execution is unavailable", model.HoldRetryRemedy, nil)
	lookup := &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{PrepareError: want}
	bindings.RunHoldList.Handler = lookup
	b, _ := channelBootstrapBridge(t, bindings)
	var problem *publicerr.Error
	if err := b.startChannelAtEnd(); !errors.As(err, &problem) || problem.Code() != want.Code() || problem.Reason() != want.Reason() {
		t.Fatal("hold lookup failure was not propagated", err)
	}
	inputs, _, _ := lookup.Observed()
	if len(inputs) != 1 || inputs[0].ID != "invented-run" {
		t.Fatal("hold lookup lost the owned run binding", inputs)
	}
	if _, err := os.Stat(b.channelDisk.path); !os.IsNotExist(err) || b.channelDisk.saved || b.out.(*bytes.Buffer).Len() != 0 {
		t.Fatal("failed hold lookup completed bootstrap or emitted a fact", err, b.channelDisk.saved)
	}
}
