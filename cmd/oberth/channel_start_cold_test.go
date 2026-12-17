package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestChannelFirstStartColdHoldObservation(t *testing.T) {
	f := newHeldStatusFixture(t)
	seedChannelStartHistory(t, f, true)
	// Retain the native Pod and journal, but discard the process-local observation.
	f.publish(nil)
	cold := channelStartHeldRun(t, f)
	if !cold.Held || len(cold.Holds) != 0 || cold.DisplayReason != model.AssistanceHoldUnknown {
		t.Fatal("cold observation was not an unresolved held run", cold)
	}
	a, diagnostic := boundMCPApplication(t, f.svc.Bindings())
	a.config.Transport = channelArrivalTransport(t, f, a.config.Transport)
	before, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	decoder, stop := channelCommandPeer(t, a)
	checkChannelUnknownNotice(t, decoder)
	checkChannelStartEvent(t, decoder, channelStartEvent{"publication.failed", before.LatestID + 1, 2})
	stop()
	end := recoverChannelStartHold(t, f)
	decoder, stop = channelCommandPeer(t, a)
	checkChannelStartEvent(t, decoder, channelStartEvent{"run.held", end, 3})
	stop()
	if diagnostic.String() == model.AssistanceHoldUnknown+"\n" {
		t.Fatal("unknown hold stopped channel")
	}
}

func checkChannelUnknownNotice(t *testing.T, decoder *json.Decoder) {
	t.Helper()
	var notice struct {
		Params struct {
			Content string
			Meta    map[string]string
		}
	}
	if err := decoder.Decode(&notice); err != nil || notice.Params.Content != "hold state unknown; read run state" || notice.Params.Meta["availability_unknown"] != "true" || !strings.HasPrefix(notice.Params.Meta["next_command"], "run_get ") {
		t.Fatal("missing fixed unknown notice", notice, err)
	}
}

func channelStartHeldRun(t *testing.T, f *heldStatusFixture) apicontract.RunRecord {
	t.Helper()
	call, err := f.svc.PrepareRunList(t.Context(), f.caller(), apicontract.RunListArgs{Own: true, Held: true})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	if err != nil || len(page.Runs) != 1 {
		t.Fatal("missing owned held run", page, err)
	}
	return page.Runs[0]
}

func recoverChannelStartHold(t *testing.T, f *heldStatusFixture) int64 {
	t.Helper()
	before, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	f.observe(t)
	h := channelCurrentNotice(t, f)
	if err := f.svc.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	after, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil || after.LatestID != before.LatestID {
		t.Fatal("observation recovery did not deduplicate the existing held event", before.LatestID, after.LatestID, err)
	}
	if warm := channelStartHeldRun(t, f); !warm.Held || len(warm.Holds) != 1 {
		t.Fatal("observation recovery did not verify the hold", warm)
	}
	return after.LatestID
}

func TestChannelRestartExcludesHoldEndedDuringGap(t *testing.T) {
	f := newHeldStatusFixture(t)
	seedChannelStartHistory(t, f, true)
	a, _ := boundMCPApplication(t, f.svc.Bindings())
	a.config.Transport = channelArrivalTransport(t, f, a.config.Transport)
	decoder, stop := channelCommandPeer(t, a)
	checkChannelRealFact(t, decoder, f, "held")
	var arrival struct {
		Params struct{ Meta map[string]string }
	}
	if err := decoder.Decode(&arrival); err != nil || arrival.Params.Meta["kind"] != "publication.failed" {
		t.Fatal(arrival, err)
	}
	stop()
	before, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	holds, err := f.published().LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal(holds, err)
	}
	expired := holds[0]
	expired.State, expired.Actionable = "expired", false
	if err := f.svc.ObserveHold(t.Context(), expired); err != nil {
		t.Fatal(err)
	}
	// Restart while the native observation still says held.
	decoder, stop = channelCommandPeer(t, a)
	checkChannelRestartSummary(t, decoder, 1, channelStartEvent{id: before.LatestID, sequence: 3})
	stop()
}
