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
	f             *fixture
	db            *store.Store
	handler       http.Handler
	first, pruned int64
	peer          channelMeterPeer
	recovering    atomic.Bool
	reads         atomic.Int32
	between       chan struct{}
}

func TestChannelOneLossAcrossPagesWithConcurrentArrival(t *testing.T) {
	p := newPagedGapFixture(t)
	readGapTestNotice(t, p.peer, "run.held", [2]int64{p.first, 1})
	p.peer.stop()
	ids := p.backlog(t)
	p.recovering.Store(true)
	resumed := runMeasuredChannelPeer(t, p.peer.config)
	gap := readGapTestNotice(t, resumed, "history_gap", [2]int64{p.first, 2})
	assertPagedGapRange(t, gap.Content, [2]int64{p.first, p.pruned})
	readPagedGapFacts(t, resumed, ids[:100], 3)
	<-p.between
	ids = append(ids, p.tip(t))
	resumed.stop()
	p.recovering.Store(false)
	restarted := runMeasuredChannelPeer(t, p.peer.config)
	readPagedGapFacts(t, restarted, ids[100:], 103)
	checkPagedGapCatchUp(t, restarted, p)
	restarted.stop()
	previous := p.tip(t)
	if err := p.db.RecordEvents(t.Context(), []stateport.EventWrite{pagedGapEvent("later-loss", at().Add(-time.Hour)), pagedGapEvent("later-kept", at())}); err != nil {
		t.Fatal(err)
	}
	p.prune(t)
	latest := p.tip(t)
	final := runMeasuredChannelPeer(t, p.peer.config)
	gap = readGapTestNotice(t, final, "history_gap", [2]int64{latest - 1, int64(len(ids) + 3)})
	assertPagedGapRange(t, gap.Content, [2]int64{previous, latest - 1})
	readGapTestNotice(t, final, "run.held", [2]int64{latest, int64(len(ids) + 4)})
	final.stop()
	t.Logf("saved=%d first pruned=%d; restart after 100 facts; concurrent tip=%d; %d retained facts delivered; distinct later pruned=%d", p.first, p.pruned, previous, len(ids), latest-1)
}

func newPagedGapFixture(t *testing.T) *pagedGapFixture {
	t.Helper()
	f, db, _, notice := realNoticeFixture(t)
	if err := f.s.Held(t.Context(), notice); err != nil {
		t.Fatal(err)
	}
	who := workerCaller()
	who.CredentialID = "paged-gap-proof"
	p := &pagedGapFixture{f: f, db: db, first: heldEvent(t, db).ID, between: make(chan struct{})}
	p.handler = serviceHTTPServer(t, f, apifake.NewAuth(who)).Handler()
	p.peer = measuredChannelPeer(t, reviewAddressTransport(p.serve), f.c.Now)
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
	if p.pauseWatch(req) {
		if err := p.db.RecordEvents(r.Context(), []stateport.EventWrite{pagedGapEvent("arriving-during-recovery", at())}); err != nil {
			return nil, err
		}
		close(p.between)
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	w := channelWriteRecorder{httptest.NewRecorder()}
	p.handler.ServeHTTP(w, r)
	return w.Result(), nil
}

func (p *pagedGapFixture) pauseWatch(req apicontract.MCPRequest) bool {
	var params struct {
		Name      string
		Arguments apicontract.EventsWaitArgs
	}
	if json.Unmarshal(req.Params, &params) != nil {
		return false
	}
	return p.recovering.Load() && req.Method == "tools/call" && params.Name == "events_wait" && !params.Arguments.Snapshot && p.reads.Add(1) == 2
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
	if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), &history); err != nil || !history.Gap || history.LostThroughID != p.pruned || len(history.Facts) != model.MaxEventPage+3 {
		t.Fatal("catch-up loss boundary or retained facts changed", history, err)
	}
}
