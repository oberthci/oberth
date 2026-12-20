package service_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

type pagedGapFixture struct {
	db                                         *store.Store
	handler                                    http.Handler
	first, pruned                              int64
	peer                                       channelMeterPeer
	reads                                      atomic.Int32
	between, ready, paused, resume, resumeLive chan struct{}
}

func TestChannelOneLossAcrossPagesWithConcurrentArrival(t *testing.T) {
	p := newPagedGapFixture(t)
	readGapTestNotice(t, p.peer, "run.held", [2]int64{p.first, 1})
	<-p.paused
	ids := p.backlog(t)
	close(p.resume)
	resumed := p.peer
	gap := readGapTestNotice(t, resumed, "history_gap", [2]int64{p.first, 2})
	assertPagedGapRange(t, gap.Content, [2]int64{p.first, p.pruned})
	readPagedGapFacts(t, resumed, ids[:100], 3)
	<-p.between
	ids = append(ids, p.tip(t))
	close(p.resumeLive)
	readPagedGapFacts(t, resumed, ids[100:], 103)
	resumed.stop()
	if err := p.db.RecordEvents(t.Context(), []stateport.EventWrite{pagedGapEvent("offline-arrival", at())}); err != nil {
		t.Fatal(err)
	}
	offline := p.tip(t)
	restarted := runMeasuredChannelPeer(t, p.peer.config, nil)
	summary := readGapTestNotice(t, restarted, "history_summary", [2]int64{offline, int64(len(ids) + 3)})
	checkGapSummary(t, summary.Content, 1, ids[len(ids)-1])
	checkPagedGapCatchUp(t, restarted, p)
	restarted.stop()
	previous := p.tip(t)
	if err := p.db.RecordEvents(t.Context(), []stateport.EventWrite{pagedGapEvent("later-loss", at().Add(-time.Hour)), pagedGapEvent("later-kept", at())}); err != nil {
		t.Fatal(err)
	}
	p.prune(t)
	latest := p.tip(t)
	final := runMeasuredChannelPeer(t, p.peer.config, nil)
	summary = readGapTestNotice(t, final, "history_summary", [2]int64{latest, int64(len(ids) + 4)})
	checkGapSummary(t, summary.Content, 1, previous)
	final.stop()
	t.Logf("saved=%d first pruned=%d; one gap across live pages; concurrent tip=%d; %d retained facts delivered; later prune summarized=%d", p.first, p.pruned, previous, len(ids), latest-1)
}

func newPagedGapFixture(t *testing.T) *pagedGapFixture {
	t.Helper()
	f, db, _, notice := realNoticeFixture(t)
	who := workerCaller()
	who.CredentialID = "paged-gap-proof"
	p := &pagedGapFixture{db: db, between: make(chan struct{}), ready: make(chan struct{}), paused: make(chan struct{}), resume: make(chan struct{}), resumeLive: make(chan struct{})}
	p.handler = apifake.BridgeLeaseHandler(serviceHTTPServer(t, f, apifake.NewAuth(who)).Handler())
	p.peer = measuredChannelPeer(t, reviewAddressTransport(p.serve), f.c.Now, nil)
	<-p.ready
	if err := f.s.Held(t.Context(), notice); err != nil {
		t.Fatal(err)
	}
	p.first = heldEvent(t, db).ID
	return p
}

func (p *pagedGapFixture) serve(r *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	r.Body = io.NopCloser(strings.NewReader(string(raw)))
	var req apicontract.MCPRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	phase := p.watchPhase(req)
	if phase == 1 {
		close(p.ready)
	}
	if phase == 2 {
		close(p.paused)
		select {
		case <-p.resume:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	if phase == 3 {
		if err := p.db.RecordEvents(r.Context(), []stateport.EventWrite{pagedGapEvent("arriving-during-recovery", at())}); err != nil {
			return nil, err
		}
		close(p.between)
		select {
		case <-p.resumeLive:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	w := channelWriteRecorder{httptest.NewRecorder()}
	p.handler.ServeHTTP(w, r)
	return w.Result(), nil
}

func (p *pagedGapFixture) watchPhase(req apicontract.MCPRequest) int32 {
	var params struct {
		Name      string
		Arguments apicontract.EventsWaitArgs
	}
	if json.Unmarshal(req.Params, &params) != nil || req.Method != "tools/call" || params.Name != "events_wait" || params.Arguments.Snapshot {
		return 0
	}
	return p.reads.Add(1)
}

func (p *pagedGapFixture) backlog(t *testing.T) []int64 {
	t.Helper()
	var batch []stateport.EventWrite
	var ids []int64
	for i := 0; i < model.MaxEventPage+1; i++ {
		batch = append(batch, pagedGapEvent(fmt.Sprintf("retained-%d", i), at()))
		ids = append(ids, p.first+int64(i)+1)
	}
	batch = append(batch, pagedGapEvent("interior-loss", at().Add(-time.Hour)), pagedGapEvent("retained-tail", at()))
	if err := p.db.RecordEvents(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	tip := p.tip(t)
	p.pruned = tip - 1
	p.prune(t)
	return append(ids, tip)
}

func (p *pagedGapFixture) prune(t *testing.T) {
	t.Helper()
	cutoff := at().Add(-3 * time.Minute)
	if err := p.db.RetainEvents(t.Context(), cutoff, cutoff); err != nil {
		t.Fatal(err)
	}
}

func (p *pagedGapFixture) tip(t *testing.T) int64 {
	t.Helper()
	page, err := p.db.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	return page.LatestID
}

func pagedGapEvent(name string, when time.Time) stateport.EventWrite {
	return stateport.EventWrite{Event: model.AgentEvent{Kind: "run.held", Repo: repository, RunID: runID, At: when}, Dedupe: name}
}

func readPagedGapFacts(t *testing.T, p channelMeterPeer, ids []int64, sequence int64) {
	t.Helper()
	for i, id := range ids {
		readGapTestNotice(t, p, "run.held", [2]int64{id, sequence + int64(i)})
	}
}

func assertPagedGapRange(t *testing.T, content string, bounds [2]int64) {
	t.Helper()
	want := fmt.Sprintf(`Facts lost between cursor %d and %d; read channel_catch_up {"event_id":%d}`, bounds[0], bounds[1], bounds[0])
	if content != want {
		t.Fatal("loss boundary followed live traffic", content, want)
	}
}

func checkPagedGapCatchUp(t *testing.T, peer channelMeterPeer, p *pagedGapFixture) {
	t.Helper()
	if err := peer.encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": "paged-history", "method": "tools/call", "params": map[string]any{"name": "channel_catch_up", "arguments": map[string]any{"event_id": p.first}}}); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		ID     string
		Result struct{ Content []struct{ Text string } }
	}
	if err := peer.decoder.Decode(&reply); err != nil || reply.ID != "paged-history" || len(reply.Result.Content) != 1 {
		t.Fatal("catch-up unavailable", reply, err)
	}
	var history struct {
		Gap           bool
		LostThroughID int64 `json:"lost_through_id"`
		Facts         []json.RawMessage
	}
	if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), &history); err != nil || !history.Gap || history.LostThroughID != p.pruned || len(history.Facts) != model.MaxEventPage+4 {
		t.Fatal("catch-up loss boundary or retained facts changed", history, err)
	}
}
