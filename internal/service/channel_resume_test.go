package service_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestChannelReportsFailedThenPassedResumeAfterRestart(t *testing.T) {
	f, _, first := endingFixture(t)
	who := workerCaller()
	who.CredentialID = "channel-proof"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	subscribed := make(chan struct{}, 16)
	acks := make(chan int, 16)
	rt := channelReceiptTransport(apifake.BridgeLeaseHandler(server.Handler()), subscribed, acks)
	peer := measuredChannelPeer(t, rt, f.c.Now, nil)
	initial := holdPushWant{kind: "run.held", words: " held; event "}
	requireChannelHoldPush(t, peer, first, initial)
	peer.stop()
	peer = runMeasuredChannelPeer(t, peer.config, nil)
	requireChannelHoldPush(t, peer, first, initial)
	select {
	case <-subscribed:
	case err := <-peer.done:
		t.Fatal("restarted channel did not subscribe", err)
	}
	// This is the late journal copy of the snapshot the restarted channel showed.
	if err := f.s.Held(t.Context(), first.Notice()); err != nil {
		t.Fatal(err)
	}
	endHoldAction(t, f, first, "resumed")
	requireResumeUnended(t, f)
	second := first
	second.Generation++
	second.Results = []model.HoldResult{{Generation: first.Generation, OperationID: "cycle-1", Outcome: "failed", ExitCode: 7}}
	f.holds.setLive(runID, []model.LiveHold{second})
	if err := f.s.ObserveHold(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	// The failed result and next hold must survive even if the native observer
	// stops before its separate Held call.
	q := apicontract.EventsWaitArgs{Own: true, Snapshot: true, AfterID: new(int64(0)), Kinds: model.CIFactKinds()}
	page := readOpenHoldSnapshot(t, f, q)
	if n := len(page.Events); n < 2 || page.Events[n-2].Kind != "run.hold_ended" || page.Events[n-1].Kind != "run.held" {
		t.Fatal("result and next hold were not journaled together", page.Events)
	}
	requireChannelHoldPush(t, peer, second, holdPushWant{kind: "run.held", words: " failed after the resume and is held again; event ", result: "resumed, failed"})

	endHoldAction(t, f, second, "resumed")
	stepEnded := time.Now() //nolint:forbidigo // Measure observer-to-host delivery in the composed test.
	observeResult(t, f, second, "passed")
	requireChannelHoldPush(t, peer, second, holdPushWant{kind: "run.hold_ended", words: " passed after the resume; event ", result: "resumed, passed"})
	t.Logf("step end reported to the completed channel push: %s", time.Since(stepEnded)) //nolint:forbidigo // Measurement only.
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	if got := readChannelResumePush(t, peer); got.Meta["kind"] != "run.finished" {
		t.Fatal("additional hold push before the run verdict", got)
	}
}

type channelResumePush struct {
	Content string
	Meta    map[string]string
}

func readChannelResumePush(t *testing.T, peer channelMeterPeer) channelResumePush {
	t.Helper()
	var frame struct {
		Method string
		Params channelResumePush
	}
	if err := peer.decoder.Decode(&frame); err != nil || frame.Method != "notifications/claude/channel" {
		t.Fatal("missing channel push", frame, err)
	}
	return frame.Params
}

type holdPushWant struct{ kind, words, result string }

func requireChannelHoldPush(t *testing.T, peer channelMeterPeer, h model.LiveHold, want holdPushWant) {
	t.Helper()
	got := readChannelResumePush(t, peer)
	if got.Meta["kind"] != want.kind || got.Meta["run"] != h.RunID || got.Meta["step"] != h.Step || got.Meta["pod_uid"] != h.PodUID ||
		got.Meta["hold_generation"] != fmt.Sprint(h.Generation) || got.Meta["result"] != want.result || !strings.Contains(got.Content, want.words) {
		t.Fatal("unexpected hold push", got)
	}
}
