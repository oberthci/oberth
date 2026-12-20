package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestChannelRestartRealHistoryAndCatchUp(t *testing.T) {
	f := newHeldStatusFixture(t)
	before := seedChannelRestartFacts(t, f)
	a, _ := boundMCPApplication(t, f.svc.Bindings())
	path := filepath.Join(a.base, "pinned", "channel.json")
	if err := client.WritePrivate(path, []byte(`{"event_id":0,"sequence":7}`)); err != nil {
		t.Fatal(err)
	}
	a.config.Transport = channelArrivalTransport(t, f, a.config.Transport)
	encoder, decoder, stop := channelCommandConnection(t, a)
	checkChannelRealFact(t, decoder, f, "held")
	var summary struct {
		Method string
		Params struct {
			Content string
			Meta    map[string]string
		}
	}
	if err := decoder.Decode(&summary); err != nil || summary.Method != "notifications/claude/channel" || summary.Params.Content != `300 older facts; channel_catch_up {"event_id":0}` || summary.Params.Meta["sequence"] != "9" {
		t.Fatal("restart did not summarize exactly the offline facts", summary, err)
	}
	var arrival struct {
		Params struct{ Meta map[string]string }
	}
	if err := decoder.Decode(&arrival); err != nil || arrival.Params.Meta["kind"] != "publication.failed" || arrival.Params.Meta["sequence"] != "10" {
		t.Fatal("new fact lost after restart", arrival, err)
	}
	if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": "history", "method": "tools/call", "params": map[string]any{"name": "channel_catch_up", "arguments": map[string]any{"event_id": 0}}}); err != nil {
		t.Fatal(err)
	}
	checkChannelRestartHistory(t, decoder, before)
	stop()
}

func seedChannelRestartFacts(t *testing.T, f *heldStatusFixture) int64 {
	t.Helper()
	before, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	history := make([]stateport.EventWrite, 299)
	for i := range history {
		history[i] = stateport.EventWrite{Event: model.AgentEvent{Kind: "run.finished", Repo: f.run.Repo, RunID: f.run.ID, At: f.owner.c.clock.Now()}, Dedupe: fmt.Sprint("invented-restart-", i)}
	}
	if err := f.owner.c.store.RecordEvents(t.Context(), history); err != nil {
		t.Fatal(err)
	}
	f.observe(t)
	hold := channelCurrentNotice(t, f)
	if err := f.svc.Held(t.Context(), hold); err != nil {
		t.Fatal(err)
	}
	return before.LatestID
}

func checkChannelRestartHistory(t *testing.T, decoder *json.Decoder, before int64) {
	t.Helper()
	var reply struct {
		ID     string
		Result struct{ Content []struct{ Text string } }
	}
	if err := decoder.Decode(&reply); err != nil || reply.ID != "history" || len(reply.Result.Content) != 1 {
		t.Fatal("catch-up did not answer", reply, err)
	}
	var recovered struct {
		Facts   []struct{ Meta map[string]string }
		HasMore bool
	}
	if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), &recovered); err != nil || len(recovered.Facts) != 301 || recovered.HasMore {
		t.Fatal("offline journal was not preserved", len(recovered.Facts), err)
	}
	// All 300 older facts remain in order, followed by the live arrival.
	for i, fact := range recovered.Facts {
		if fact.Meta["event_id"] != strconv.FormatInt(before+int64(i)+1, 10) {
			t.Fatal("catch-up lost journal order", i, fact)
		}
	}
}

func TestChannelRealJournalSurvivesFiveMinuteOutage(t *testing.T) {
	for _, outage := range []struct {
		name   string
		status int
		cause  error
	}{
		{name: "connection-refused", cause: &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}},
		{name: "read-timeout", cause: &net.OpError{Op: "read", Err: syscall.ETIMEDOUT}},
		{name: "network-unreachable", cause: &net.OpError{Op: "dial", Err: syscall.ENETUNREACH}},
		{name: "RPC-restart", status: http.StatusOK},
		{name: "HTTP-restart", status: http.StatusServiceUnavailable},
	} {
		t.Run(outage.name, func(t *testing.T) {
			testChannelRealJournalOutage(t, outage.status, outage.cause)
		})
	}
}

func testChannelRealJournalOutage(t *testing.T, status int, cause error) {
	t.Helper()
	f := newHeldStatusFixture(t)
	f.observe(t)
	before, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	a, diagnostic := boundMCPApplication(t, f.svc.Bindings())
	path := filepath.Join(a.base, "pinned", "channel.json")
	cursor, _ := json.Marshal(map[string]any{"event_id": before.LatestID, "sequence": 7})
	if err := client.WritePrivate(path, cursor); err != nil {
		t.Fatal(err)
	}
	outage := &channelServerOutage{status: status, cause: cause, fixture: f, now: f.owner.c.clock.Now(), started: f.owner.c.clock.Now()}
	a.config.Now = func() time.Time { return outage.now }
	a.config.Wait = outage.wait
	a.config.Transport = outage.transport(a.config.Transport)
	decoder, stop := channelCommandPeer(t, a)
	// The complete observation has an open hold even without a retained held event.
	checkChannelStartEvent(t, decoder, channelStartEvent{"run.held", before.LatestID, 8})
	var frame struct {
		Params struct{ Meta map[string]string }
	}
	if err := decoder.Decode(&frame); err != nil || frame.Params.Meta["kind"] != "publication.failed" || frame.Params.Meta["event_id"] != fmt.Sprint(before.LatestID+1) || frame.Params.Meta["sequence"] != "9" {
		stop()
		t.Fatal("outage lost or repeated the recorded fact", frame, err, diagnostic.String())
	}
	stop()
	if !outage.recorded || outage.now.Sub(outage.started) < 5*time.Minute {
		t.Fatal("five-minute refusal not exercised", outage.now.Sub(outage.started))
	}
}

type channelServerOutage struct {
	status       int
	cause        error
	fixture      *heldStatusFixture
	now, started time.Time
	recorded     bool
}

func (o *channelServerOutage) wait(ctx context.Context, delay time.Duration) error {
	o.now = o.now.Add(delay)
	if !o.recorded && o.now.Sub(o.started) >= 2*time.Minute {
		event := stateport.EventWrite{Event: model.AgentEvent{Kind: "publication.failed", Repo: o.fixture.run.Repo, RunID: o.fixture.run.ID, At: o.now}, Dedupe: "invented-outage-arrival"}
		if err := o.fixture.owner.c.store.RecordEvents(ctx, []stateport.EventWrite{event}); err != nil {
			return err
		}
		o.recorded = true
	}
	return ctx.Err()
}

func (o *channelServerOutage) transport(next http.RoundTripper) http.RoundTripper {
	return testTransport(func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var req apicontract.MCPRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		var params struct {
			Name      string
			Arguments apicontract.EventsWaitArgs
		}
		_ = json.Unmarshal(req.Params, &params)
		if params.Name == "events_wait" && !params.Arguments.Snapshot && o.now.Sub(o.started) < 5*time.Minute {
			if o.cause != nil {
				return nil, o.cause
			}
			return o.restartResponse(r, req), nil
		}
		return next.RoundTrip(r)
	})
}

func (o *channelServerOutage) restartResponse(r *http.Request, req apicontract.MCPRequest) *http.Response {
	problem := map[string]string{"code": "unavailable", "reason": "Server is restarting.", "remedy": "Read state after reconnecting."}
	var reply any = problem
	if o.status == http.StatusOK {
		reply = map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32001, "message": "Server is restarting.", "data": problem}}
	}
	data, _ := json.Marshal(reply)
	return &http.Response{StatusCode: o.status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(data)), Request: r}
}
