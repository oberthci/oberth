package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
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
	checkChannelUnresolvedStart(t, a, diagnostic)
	end := recoverChannelStartHold(t, f)
	decoder, stop := channelCommandPeer(t, a)
	checkChannelRealFact(t, decoder, f, "held")
	var arrival struct {
		Params struct{ Meta map[string]string }
	}
	if err := decoder.Decode(&arrival); err != nil || arrival.Params.Meta["kind"] != "publication.failed" || arrival.Params.Meta["event_id"] != fmt.Sprint(end+1) || arrival.Params.Meta["sequence"] != "2" {
		t.Fatal("recovered first start replayed history or repeated the hold", arrival, err)
	}
	stop()
	if err := f.svc.Finished(t.Context(), service.FinishedRun{RunID: f.run.ID, Status: stepmodel.RunFailed, Reason: "step failed"}); err != nil {
		t.Fatal(err)
	}
	decoder, stop = channelCommandPeer(t, a)
	checkChannelRealFact(t, decoder, f, "held")
	checkChannelRestartSummary(t, decoder, 1, channelStartEvent{id: end + 1, sequence: 4})
	stop()
}

func checkChannelUnresolvedStart(t *testing.T, a application, diagnostic *bytes.Buffer) {
	t.Helper()
	decoder, stop := channelCommandPeer(t, a)
	var notice struct{ Params struct{ Content string } }
	if err := decoder.Decode(&notice); err != nil || notice.Params.Content != "Channel stopped; read run state" {
		t.Fatal("missing stop notice", notice, err)
	}
	var frame json.RawMessage
	if err := decoder.Decode(&frame); err != io.EOF {
		t.Fatal("unresolved first start did not stop before a push", string(frame), err)
	}
	stop()
	if diagnostic.String() != model.AssistanceHoldUnknown+"\n" {
		t.Fatal("missing transient hold refusal", diagnostic.String())
	}
	if _, err := os.Stat(filepath.Join(a.base, "pinned", "channel.json")); !os.IsNotExist(err) {
		t.Fatal("unresolved first start persisted a completed cursor", err)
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
	h := model.HeldNotice{RunID: f.run.ID, Step: f.run.Admission.Plan.Entries[0].Path, NodeID: "node", PodUID: "pod", Generation: 1, HeldSince: f.owner.c.clock.Now(), OpenBy: f.owner.c.clock.Now().Add(30 * time.Minute), SecondsAfterOpen: 1800}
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
