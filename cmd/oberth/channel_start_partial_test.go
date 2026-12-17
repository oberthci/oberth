package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
)

type channelPartialHoldPods struct {
	*holdListReleasePods
	failed string
}

func (p *channelPartialHoldPods) Exec(ctx context.Context, q argojob.ExecRequest) error {
	if q.Pod == p.failed {
		return io.ErrUnexpectedEOF
	}
	return p.holdListReleasePods.Exec(ctx, q)
}

func TestChannelFirstStartPartialHoldObservation(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprint("partial=", partial), func(t *testing.T) {
			f, pods, end := channelSiblingHoldFixture(t)
			if partial {
				pods.failed = pods.other.Name
				observePartialChannelHolds(t, f)
			}
			checkPartialChannelSnapshot(t, f, partial)
			a, _ := boundMCPApplication(t, f.svc.Bindings())
			a.config.Transport = channelArrivalTransport(t, f, a.config.Transport)
			decoder, stop := channelCommandPeer(t, a)
			if partial {
				checkChannelPartialNotices(t, decoder)
			} else {
				checkChannelStartEvent(t, decoder, channelStartEvent{"run.held", end, 1})
				checkChannelStartEvent(t, decoder, channelStartEvent{"run.held", end, 2})
			}
			checkChannelStartEvent(t, decoder, channelStartEvent{"publication.failed", end + 1, 3})
			stop()
			pods.failed = ""
			recoverChannelSiblingHolds(t, f, end+1)
			next := stateport.EventWrite{Event: model.AgentEvent{Kind: "publication.failed", Repo: f.run.Repo, RunID: f.run.ID, At: f.owner.c.clock.Now()}, Dedupe: "invented-mixed-restart-arrival"}
			if err := f.owner.c.store.RecordEvents(t.Context(), []stateport.EventWrite{next}); err != nil {
				t.Fatal(err)
			}
			decoder, stop = channelCommandPeer(t, a)
			checkChannelStartEvent(t, decoder, channelStartEvent{"run.held", end + 2, 4})
			checkChannelStartEvent(t, decoder, channelStartEvent{"run.held", end + 2, 5})
			checkChannelRestartSummary(t, decoder, 1, channelStartEvent{id: end + 1, sequence: 6})
			stop()
		})
	}
}

func channelSiblingHoldFixture(t *testing.T) (*heldStatusFixture, *channelPartialHoldPods, int64) {
	t.Helper()
	seed, siblings, _ := newSiblingStatusFixture(t)
	pods := &channelPartialHoldPods{holdListReleasePods: &holdListReleasePods{siblingStatusPods: siblings}}
	pods.other.Status.ContainerStatuses[0].Ready = true
	config := seed.config
	config.Pods = pods
	f := heldStatusFor(t, seed.owner, config, seed.run.ID)
	steps, err := f.owner.c.store.Steps(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	steps = append(steps, stepmodel.RunStep{Path: f.run.Admission.Plan.Entries[1].Path, Name: "other", Status: stepmodel.StepRunning, AttemptCount: 1,
		Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: f.run.Origin.NativeUID()},
		Attempts:   []stepmodel.StepAttempt{{NodeID: "other", PodName: pods.other.Name, Status: stepmodel.StepRunning}}})
	if err := f.owner.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: steps}); err != nil {
		t.Fatal(err)
	}
	observeReleaseSiblings(t, f)
	for _, h := range channelStartHeldRun(t, f).Holds {
		if err := f.svc.Held(t.Context(), h.HeldNotice); err != nil {
			t.Fatal(err)
		}
	}
	end, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	return f, pods, end.LatestID
}

func observePartialChannelHolds(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	ctx, cancel := testwait.Context(t)
	defer cancel()
	c := f.config
	c.Runs = heldObservationRuns{heldObservationRunStore: c.Runs, id: f.run.ID}
	// Stop after the verified hold's completed report, rather than its sibling's error.
	c.Reporter = heldStatusReporter{stop: cancel}
	e := argojob.New(c)
	if err := e.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("partial native observer", err)
	}
	f.publish(e)
}

func checkPartialChannelSnapshot(t *testing.T, f *heldStatusFixture, partial bool) {
	t.Helper()
	native, err := f.published().LiveHolds(t.Context(), f.run)
	if err != nil || len(native) != 2 {
		t.Fatal("missing sibling observation", native, err)
	}
	unknown := 0
	for _, h := range native {
		if h.AvailabilityUnknown {
			unknown++
		}
	}
	if unknown != boolInt(partial) {
		t.Fatal("fixture did not observe exactly one unknown sibling", native)
	}
	run := channelStartHeldRun(t, f)
	if !run.Held || len(run.Holds) != 2-unknown || run.DisplayReason != stepmodel.ReasonHeld {
		t.Fatal("run projection did not hide only the unknown sibling", run)
	}
	call, err := f.svc.PrepareRunHoldList(t.Context(), f.caller(), apicontract.RunHoldListArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := call(t.Context())
	if err != nil || len(listed.Holds) != len(native) {
		t.Fatal("complete hold API lost the sibling observation", listed, err)
	}
}

func recoverChannelSiblingHolds(t *testing.T, f *heldStatusFixture, end int64) {
	t.Helper()
	observeReleaseSiblings(t, f)
	warm := channelStartHeldRun(t, f)
	if len(warm.Holds) != 2 {
		t.Fatal("observer did not recover both holds", warm)
	}
	for _, h := range warm.Holds {
		if err := f.svc.Held(t.Context(), h.HeldNotice); err != nil {
			t.Fatal(err)
		}
	}
	after, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil || after.LatestID != end {
		t.Fatal("recovery should deduplicate existing held events", end, after.LatestID, err)
	}
}

type channelStartEvent struct {
	kind     string
	id       int64
	sequence int
}

func checkChannelStartEvent(t *testing.T, decoder *json.Decoder, want channelStartEvent) {
	t.Helper()
	var frame struct {
		Params struct{ Meta map[string]string }
	}
	if err := decoder.Decode(&frame); err != nil || frame.Params.Meta["kind"] != want.kind || frame.Params.Meta["event_id"] != fmt.Sprint(want.id) || frame.Params.Meta["sequence"] != fmt.Sprint(want.sequence) {
		t.Fatal("channel lost or repeated a startup fact", frame, err)
	}
}

func checkChannelRestartSummary(t *testing.T, decoder *json.Decoder, count int, cursor channelStartEvent) {
	t.Helper()
	var frame struct {
		Params struct {
			Content string
			Meta    map[string]string
		}
	}
	if err := decoder.Decode(&frame); err != nil || frame.Params.Content != fmt.Sprintf(`%d older facts; channel_catch_up {"event_id":%d}`, count, cursor.id) || frame.Params.Meta["sequence"] != fmt.Sprint(cursor.sequence) {
		t.Fatal("missing restart summary", frame, err)
	}
}

func checkChannelPartialNotices(t *testing.T, decoder *json.Decoder) {
	t.Helper()
	// The verified sibling and unreadable sibling each arrive once.
	var notices [2]struct {
		Params struct {
			Content string
			Meta    map[string]string
		}
	}
	unknown, known := 0, 0
	for i := range notices {
		if err := decoder.Decode(&notices[i]); err != nil {
			t.Fatal(err)
		}
		if notices[i].Params.Content == "hold state unknown; read run state" {
			unknown++
		} else if notices[i].Params.Meta["kind"] == "run.held" {
			known++
		}
	}
	if unknown != 1 || known != 1 {
		t.Fatal("lost partial snapshot", notices)
	}
}
