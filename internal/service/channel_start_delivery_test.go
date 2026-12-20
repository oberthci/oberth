package service_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestChannelStartupRecordsBothOpenHolds(t *testing.T) {
	f, db, first := observationHoldFixture(t)
	second := first
	second.NodeID, second.PodUID, second.PodName = "another-node", "another-pod-uid", "another-pod"
	unknown := first
	unknown.NodeID, unknown.AvailabilityUnknown = "unknown-node", true
	f.holds.setLive(runID, []model.LiveHold{first, second, unknown})
	for _, h := range []model.LiveHold{first, second} {
		if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
			t.Fatal(err)
		}
	}
	tip := stateport.EventWrite{Event: model.AgentEvent{Kind: "run.updated", Repo: repository, RunID: runID, At: at()}, Dedupe: "startup-unrelated"}
	if err := db.RecordEvents(t.Context(), []stateport.EventWrite{tip}); err != nil {
		t.Fatal(err)
	}
	page, err := db.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}

	who := workerCaller()
	who.CredentialID = "channel-proof"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	handler := apifake.BridgeLeaseHandler(server.Handler())
	rt := reviewAddressTransport(func(r *http.Request) (*http.Response, error) {
		w := channelWriteRecorder{httptest.NewRecorder()}
		handler.ServeHTTP(w, r)
		return w.Result(), nil
	})
	peer := measuredChannelPeer(t, rt, f.c.Now, nil)
	assertStartupHoldNotices(t, peer.decoder, page.LatestID, []model.LiveHold{first, second, unknown})
	for _, h := range []model.LiveHold{first, second} {
		requireToldPaths(t, db, channelHoldAction(t, db, h.HeldNotice), "channel")
	}
	people, err := db.HoldParticipants(t.Context(), channelHoldAction(t, db, unknown.HeldNotice))
	if err != nil || len(people) != 0 {
		t.Fatalf("unknown startup hold has delivery receipts: %v (%v)", people, err)
	}
}

func assertStartupHoldNotices(t *testing.T, decoder *json.Decoder, tip int64, holds []model.LiveHold) {
	t.Helper()
	for i, h := range holds {
		var frame struct {
			Method string
			Params struct{ Meta map[string]string }
		}
		err := decoder.Decode(&frame)
		meta := frame.Params.Meta
		if err != nil || frame.Method != "notifications/claude/channel" || meta["run"] != h.RunID ||
			meta["kind"] != "run.held" || meta["event_id"] != strconv.FormatInt(tip, 10) ||
			meta["sequence"] != strconv.Itoa(i+1) {
			t.Fatalf("unexpected startup hold frame: %+v (%v)", frame, err)
		}
	}
}
