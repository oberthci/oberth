package service_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestChannelRealRetentionGapRecoveryAndRestart(t *testing.T) {
	f, db, _, notice := realNoticeFixture(t)
	if err := f.s.Held(t.Context(), notice); err != nil {
		t.Fatal(err)
	}
	first := heldEvent(t, db)
	who := workerCaller()
	who.CredentialID = "channel-gap-proof"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	handler := apifake.BridgeLeaseHandler(server.Handler())
	rt := reviewAddressTransport(func(r *http.Request) (*http.Response, error) {
		w := channelWriteRecorder{httptest.NewRecorder()}
		handler.ServeHTTP(w, r)
		return w.Result(), nil
	})
	peer := measuredChannelPeer(t, rt, f.c.Now, nil)
	readGapTestNotice(t, peer, "history_summary", [2]int64{first.ID, 1})
	peer.stop()
	notice.PodUID, notice.Generation = "offline-pod", notice.Generation+1
	if err := f.s.Held(t.Context(), notice); err != nil {
		t.Fatal(err)
	}
	cutoff := at().Add(-3 * time.Minute)
	if err := db.RetainEvents(t.Context(), cutoff, cutoff); err != nil {
		t.Fatal(err)
	}
	recordGapTestHold(t, f, &notice, "retained-node")
	retained := heldEvent(t, db)
	resumed := runMeasuredChannelPeer(t, peer.config, nil)
	summary := readGapTestNotice(t, resumed, "history_summary", [2]int64{retained.ID, 2})
	checkGapSummary(t, summary.Content, 1, first.ID)
	checkGapTestCatchUp(t, resumed, first.ID, retained.ID)
	recordGapTestHold(t, f, &notice, "live-node")
	live := latestGapTestHold(t, db)
	readGapTestNotice(t, resumed, "run.held", [2]int64{live.ID, 3})
	resumed.stop()
	recordGapTestHold(t, f, &notice, "restart-node")
	newest := latestGapTestHold(t, db)
	restarted := runMeasuredChannelPeer(t, peer.config, nil)
	summary = readGapTestNotice(t, restarted, "history_summary", [2]int64{newest.ID, 4})
	checkGapSummary(t, summary.Content, 1, live.ID)
	restarted.stop()
	t.Logf("real retention: saved=%d retained=%d live=%d restart=%d; restart summaries, catch-up loss range available, live facts unchanged", first.ID, retained.ID, live.ID, newest.ID)
}

func recordGapTestHold(t *testing.T, f *fixture, h *model.HeldNotice, node string) {
	t.Helper()
	h.NodeID, h.PodUID, h.Generation, h.HeldSince = node, node+"-pod", h.Generation+1, at()
	if err := f.s.Held(t.Context(), *h); err != nil {
		t.Fatal(err)
	}
}

func readGapTestNotice(t *testing.T, p channelMeterPeer, kind string, cursor [2]int64) struct {
	Content string
	Meta    map[string]string
} {
	t.Helper()
	var frame struct {
		Method string
		Params struct {
			Content string
			Meta    map[string]string
		}
	}
	if err := p.decoder.Decode(&frame); err != nil || frame.Method != "notifications/claude/channel" || frame.Params.Meta["kind"] != kind || frame.Params.Meta["event_id"] != fmt.Sprint(cursor[0]) || frame.Params.Meta["sequence"] != fmt.Sprint(cursor[1]) {
		if err != nil {
			t.Fatal("channel ended", err, <-p.done)
		}
		t.Fatal("gap recovery lost or repeated a notice", frame, err)
	}
	return frame.Params
}

func checkGapTestCatchUp(t *testing.T, p channelMeterPeer, after, retained int64) {
	t.Helper()
	if err := p.encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": "gap-recovery", "method": "tools/call", "params": map[string]any{"name": "channel_catch_up", "arguments": map[string]any{"event_id": after}}}); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		ID     string
		Result struct{ Content []struct{ Text string } }
	}
	if err := p.decoder.Decode(&reply); err != nil || reply.ID != "gap-recovery" || len(reply.Result.Content) != 1 {
		t.Fatal("catch-up unavailable after gap", reply, err)
	}
	var history struct {
		Gap           bool
		LostAfterID   int64 `json:"lost_after_id"`
		LostThroughID int64 `json:"lost_through_id"`
		Facts         []struct{ Meta map[string]string }
	}
	if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), &history); err != nil || !history.Gap || history.LostAfterID != after || history.LostThroughID != retained-1 || len(history.Facts) != 1 || history.Facts[0].Meta["event_id"] != fmt.Sprint(retained) {
		t.Fatal("retained facts or loss range unavailable", history, err)
	}
}

func latestGapTestHold(t *testing.T, db *store.Store) model.AgentEvent {
	t.Helper()
	page, err := db.Events(t.Context(), stateport.EventFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var last model.AgentEvent
	for _, e := range page.Events {
		if e.Kind == "run.held" {
			last = e
		}
	}
	if last.ID == 0 {
		t.Fatal("hold absent from real event list")
	}
	return last
}

func checkGapSummary(t *testing.T, content string, count int, after int64) {
	t.Helper()
	if content != fmt.Sprintf(`%d older facts; channel_catch_up {"event_id":%d}`, count, after) {
		t.Fatal("restart lost its catch-up boundary", content)
	}
}
