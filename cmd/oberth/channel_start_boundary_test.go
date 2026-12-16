package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestChannelHoldCommittedAfterStartBoundary(t *testing.T) {
	for _, history := range []int{1, 200} {
		t.Run(fmt.Sprint(history), func(t *testing.T) {
			channelHoldAfterBoundary(t, history, false)
		})
	}
}

func channelHoldAfterBoundary(t *testing.T, history int, beforeCursor bool) {
	t.Helper()
	f := newHeldStatusFixture(t)
	seed := make([]stateport.EventWrite, history)
	data, _ := json.Marshal(model.HeldNotice{NodeID: "old-node", HeldSince: f.owner.c.clock.Now().Add(-time.Hour)})
	for i := range seed {
		seed[i] = stateport.EventWrite{Event: model.AgentEvent{Kind: "run.held", Repo: f.run.Repo, RunID: f.run.ID, At: f.owner.c.clock.Now().Add(-time.Hour), Data: data}, Dedupe: fmt.Sprint("invented-before-start-", i)}
	}
	if err := f.owner.c.store.RecordEvents(t.Context(), seed); err != nil {
		t.Fatal(err)
	}
	before, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := boundMCPApplication(t, f.svc.Bindings())
	transport := channelArrivalTransport(t, f, a.config.Transport)
	var once sync.Once
	commit := func() {
		f.observe(t)
		h := model.HeldNotice{RunID: f.run.ID, Step: f.run.Admission.Plan.Entries[0].Path, NodeID: "node", PodUID: "pod", Generation: 1, HeldSince: f.owner.c.clock.Now(), OpenBy: f.owner.c.clock.Now().Add(30 * time.Minute), SecondsAfterOpen: 1800}
		if err := f.svc.Held(t.Context(), h); err != nil {
			t.Error(err)
		}
	}
	if beforeCursor {
		once.Do(commit)
	}
	a.config.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var req apicontract.MCPRequest
		var params struct{ Name string }
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(req.Params, &params)
		if req.Method == "tools/call" && params.Name == "run_list" {
			once.Do(commit)
		}
		return transport.RoundTrip(r)
	})
	decoder, stop := channelCommandPeer(t, a)
	checkChannelStartEvent(t, decoder, channelStartEvent{"run.held", before.LatestID + 1, 1})
	checkChannelStartEvent(t, decoder, channelStartEvent{"publication.failed", before.LatestID + 2, 2})
	stop()
}

func TestChannelHoldJournalAfterBootstrap(t *testing.T) {
	f := newHeldStatusFixture(t)
	if err := f.owner.c.store.RecordEvents(t.Context(), []stateport.EventWrite{{Event: model.AgentEvent{Kind: "publication.failed", Repo: f.run.Repo, RunID: f.run.ID, At: f.owner.c.clock.Now()}, Dedupe: "invented-before-observation"}}); err != nil {
		t.Fatal(err)
	}
	f.observe(t)
	before, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := boundMCPApplication(t, f.svc.Bindings())
	transport := channelArrivalTransport(t, f, a.config.Transport)
	var once sync.Once
	a.config.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var req apicontract.MCPRequest
		var params struct {
			Name      string
			Arguments apicontract.EventsWaitArgs
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(req.Params, &params)
		if req.Method == "tools/call" && params.Name == "events_wait" && !params.Arguments.Snapshot {
			once.Do(func() {
				h := model.HeldNotice{RunID: f.run.ID, Step: f.run.Admission.Plan.Entries[0].Path, NodeID: "node", PodUID: "pod", Generation: 1, HeldSince: f.owner.c.clock.Now(), OpenBy: f.owner.c.clock.Now().Add(30 * time.Minute), SecondsAfterOpen: 1800}
				if err := f.svc.Held(t.Context(), h); err != nil {
					t.Error(err)
				}
			})
		}
		return transport.RoundTrip(r)
	})
	decoder, stop := channelCommandPeer(t, a)
	checkChannelStartEvent(t, decoder, channelStartEvent{"run.held", before.LatestID, 1})
	var next struct {
		Params struct{ Meta map[string]string }
	}
	if err := decoder.Decode(&next); err != nil || next.Params.Meta["kind"] != "publication.failed" || next.Params.Meta["sequence"] != "2" {
		t.Fatal("late journal write repeated the bootstrapped hold", next, err)
	}
	stop()
}

func TestChannelHoldCommittedBeforeStartBoundary(t *testing.T) {
	for _, history := range []int{1, 200} {
		t.Run(fmt.Sprint(history), func(t *testing.T) { channelHoldAfterBoundary(t, history, true) })
	}
}
