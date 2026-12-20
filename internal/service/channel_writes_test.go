package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"

	"sync"
	"sync/atomic"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

type channelWriteStore struct {
	*store.Store
	inserts, updates, active, maximum, reads atomic.Int64
	subscribed                               chan struct{}
	queried                                  chan int64
}

func (s *channelWriteStore) InsertObservation(ctx context.Context, v stateport.ObservationRecord) error {
	s.inserts.Add(1)
	return s.Store.InsertObservation(ctx, v)
}
func (s *channelWriteStore) SaveObservation(ctx context.Context, v stateport.ObservationRecord, revision int64) (bool, error) {
	s.updates.Add(1)
	return s.Store.SaveObservation(ctx, v, revision)
}
func (s *channelWriteStore) Events(ctx context.Context, q stateport.EventFilter) (model.EventPage, error) {
	page, err := s.Store.Events(ctx, q)
	n := s.reads.Add(1)
	s.queried <- n
	return page, err
}
func (s *channelWriteStore) beginRead(req apicontract.MCPRequest) func() {
	var params struct {
		Name      string
		Arguments apicontract.EventsWaitArgs
	}
	_ = json.Unmarshal(req.Params, &params)
	if req.Method != "tools/call" || params.Name != "events_wait" || params.Arguments.Snapshot {
		return func() {}
	}
	n := s.active.Add(1)
	for old := s.maximum.Load(); n > old; old = s.maximum.Load() {
		if s.maximum.CompareAndSwap(old, n) {
			break
		}
	}
	s.subscribed <- struct{}{}
	return func() { s.active.Add(-1) }
}

func TestChannelWritesNoTaskRowsPerFact(t *testing.T) {
	for _, pushOnly := range []bool{false, true} {
		t.Run(fmt.Sprint(pushOnly), func(t *testing.T) { checkChannelWritesNoTaskRowsPerFact(t, pushOnly) })
	}
}

//nolint:gochecknoglobals // Both channel identities start with private copies of the same full quota.
var channelQuotaBaseline = seedLandedBaseline(realNoticeBaseline, fillChannelTaskQuota)

func checkChannelWritesNoTaskRowsPerFact(t *testing.T, pushOnly bool) {
	t.Helper()
	f, db, _, notice := noticeFixtureFromBaseline(t, channelQuotaBaseline)
	meter := &channelWriteStore{Store: db, subscribed: make(chan struct{}, 16), queried: make(chan int64, 64)}
	f.c.Events = meter
	f.restart(t)
	who := workerCaller()
	who.CredentialID = "channel-proof"
	if pushOnly {
		who.Actor.Scope = []string{":push", repository}
		f.store.Actors[who.Actor.Fingerprint] = who.Actor
	}
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	handler := apifake.BridgeLeaseHandler(server.Handler())
	rt := reviewAddressTransport(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var req apicontract.MCPRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if req.SupportsTasks() || req.Method == "tasks/get" {
			t.Error("channel requested retained observation work")
		}
		end := meter.beginRead(req)
		defer end()
		w := channelWriteRecorder{httptest.NewRecorder()}
		handler.ServeHTTP(w, r)
		return w.Result(), nil
	})
	peer := measuredChannelPeer(t, rt, f.c.Now, nil)
	awaitMeasuredRead(t, meter, peer)
	first := awaitMeasuredQuery(t, meter, peer, 0)
	unrelated := stateport.EventWrite{Event: model.AgentEvent{Kind: "run.updated", Repo: repository, RunID: runID, At: at()}, Dedupe: "channel-unrelated"}
	if err := db.RecordEvents(t.Context(), []stateport.EventWrite{unrelated}); err != nil {
		t.Fatal(err)
	}
	_ = awaitMeasuredQuery(t, meter, peer, first)
	if err := f.s.Held(t.Context(), notice); err != nil {
		t.Fatal(err)
	}
	readMeasuredChannelNotice(t, peer.decoder)
	awaitMeasuredRead(t, meter, peer)
	recordChannelBatch(t, db, notice)
	for range 3 {
		readMeasuredChannelNotice(t, peer.decoder)
	}
	awaitMeasuredRead(t, meter, peer)
	peer.catchUp(t)
	q := channelHoldAction(t, db, notice)
	p := requireToldPaths(t, db, q, "channel")
	who.Agent, who.Host, who.LeaseSession = p.Label, p.Host, p.Session
	equalHoldGaps(t, f.s.RecordHoldDelivery(t.Context(), who, []model.HeldNotice{notice}, at()), nil)
	requireToldPaths(t, db, q, "channel,wait")
	if meter.inserts.Load() != 0 || meter.updates.Load() != 0 || meter.maximum.Load() != 1 {
		t.Fatal("channel multiplied server writes or watches", meter.inserts.Load(), meter.updates.Load(), meter.maximum.Load())
	}
	peer.stop()
	if meter.active.Load() != 0 {
		t.Fatal("channel left a live subscription")
	}
	t.Logf("4 facts (1 isolated + 3 in one batch), an unrelated-write wake and explicit catch-up: observation INSERT attempts=%d UPDATE attempts=%d; maximum live watches=%d; retained-task cap=1024", meter.inserts.Load(), meter.updates.Load(), meter.maximum.Load())
}

func channelHoldAction(t *testing.T, db *store.Store, notice model.HeldNotice) stateport.HoldAction {
	t.Helper()
	r, err := db.Run(t.Context(), notice.RunID)
	if err != nil {
		t.Fatal(err)
	}
	return stateport.HoldAction{RunID: r.ID, NodeID: notice.NodeID, PodUID: notice.PodUID, Cycle: &stateport.AssistCycleChange{Generation: notice.Generation, NativeUID: r.Origin.NativeUID()}}
}

func requireToldPaths(t *testing.T, db *store.Store, q stateport.HoldAction, want string) model.HoldParticipant {
	t.Helper()
	people, err := db.HoldParticipants(t.Context(), q)
	if err != nil || len(people) != 1 {
		t.Fatalf("expected one delivery record, got %d (%v)", len(people), err)
	}
	if actual := strings.Join(people[0].ToldVia, ","); people[0].ToldAt == nil || actual != want {
		t.Fatalf("expected delivery paths %s, got %s", want, actual)
	}
	return people[0]
}

func fillChannelTaskQuota(t *testing.T, db *store.Store) {
	t.Helper()
	// The identity's retained-task allowance is full before the channel starts.
	for i := range 1024 {
		row := stateport.ObservationRecord{ID: fmt.Sprint("kept-", i), Owner: caller().Identity, Tool: "events_wait", Status: "cancelled", Revision: 1, Created: at(), Updated: at(), Deadline: at(), Expires: at().Add(25 * time.Hour), State: json.RawMessage(`{}`)}
		if err := db.InsertObservation(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
}

func recordChannelBatch(t *testing.T, db *store.Store, notice model.HeldNotice) {
	t.Helper()
	writes := []stateport.EventWrite{}
	for i := range 3 {
		notice.NodeID = fmt.Sprint("batch-node-", i)
		data, _ := json.Marshal(notice)
		writes = append(writes, stateport.EventWrite{Event: model.AgentEvent{Kind: "run.held", Repo: repository, RunID: runID, At: at(), Data: data}, Dedupe: notice.NodeID})
	}
	if err := db.RecordEvents(t.Context(), writes); err != nil {
		t.Fatal(err)
	}
}

type channelMeterPeer struct {
	encoder *json.Encoder
	decoder *json.Decoder
	stop    func()
	done    <-chan error
	config  client.BridgeConfig
}

func measuredChannelPeer(t *testing.T, rt http.RoundTripper, now func() time.Time, wrapHost func(io.Writer) io.Writer) channelMeterPeer {
	t.Helper()
	base := t.TempDir()
	if err := os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(base, "measured")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"installation.json": `{"server_url":"https://127.0.0.1/mcp","uplink":true}`, "token": "valid", "channel.json": `{"event_id":0,"sequence":0}`} {
		if err := client.WritePrivate(filepath.Join(profile, name), []byte(value)); err != nil {
			t.Fatal(err)
		}
	}
	return runMeasuredChannelPeer(t, client.BridgeConfig{Base: base, Profile: "measured", Channel: true, Config: client.Config{Transport: rt, Now: now, Wait: func(context.Context, time.Duration) error { return fmt.Errorf("unexpected read retry") }}}, wrapHost)
}

func runMeasuredChannelPeer(t *testing.T, config client.BridgeConfig, wrapHost func(io.Writer) io.Writer) channelMeterPeer {
	t.Helper()
	in, input := io.Pipe()
	output, out := io.Pipe()
	done := make(chan error, 1)
	go func() {
		var host io.Writer = out
		if wrapHost != nil {
			host = wrapHost(out)
		}
		err := client.Bridge(t.Context(), in, host, config)
		done <- err
		close(done)
		_ = in.CloseWithError(err)
		_ = out.CloseWithError(err)
	}()
	stop := sync.OnceFunc(func() { _ = input.Close(); _ = output.Close(); <-done })
	t.Cleanup(stop)
	peer := channelMeterPeer{encoder: json.NewEncoder(input), decoder: json.NewDecoder(output), stop: stop, done: done, config: config}
	if err := peer.encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-11-25"}}); err != nil {
		t.Fatal(err)
	}
	var frame json.RawMessage
	if err := peer.decoder.Decode(&frame); err != nil {
		t.Fatal(err)
	}
	if err := peer.encoder.Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		t.Fatal(err)
	}
	return peer
}

func awaitMeasuredQuery(t *testing.T, meter *channelWriteStore, peer channelMeterPeer, after int64) int64 {
	t.Helper()
	for {
		select {
		case n := <-meter.queried:
			if n > after {
				return n
			}
		case err := <-peer.done:
			t.Fatal("channel ended before reading events", err)
			return 0
		}
	}
}

func awaitMeasuredRead(t *testing.T, meter *channelWriteStore, peer channelMeterPeer) {
	t.Helper()
	select {
	case <-meter.subscribed:
	case err := <-peer.done:
		t.Fatal("channel ended before starting its read", err)
	}
}

func readMeasuredChannelNotice(t *testing.T, decoder *json.Decoder) {
	t.Helper()
	var frame struct{ Method string }
	if err := decoder.Decode(&frame); err != nil || frame.Method != "notifications/claude/channel" {
		t.Fatal("channel did not deliver a fact", frame, err)
	}
}

func (p channelMeterPeer) catchUp(t *testing.T) {
	t.Helper()
	if err := p.encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": "catch-up", "method": "tools/call", "params": map[string]any{"name": "channel_catch_up", "arguments": map[string]any{"event_id": 0}}}); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		ID     string
		Error  any
		Result struct{ Content []struct{ Text string } }
	}
	if err := p.decoder.Decode(&reply); err != nil || reply.Error != nil || reply.ID != "catch-up" || len(reply.Result.Content) != 1 {
		t.Fatal("catch-up did not complete", reply, err)
	}
	var result struct{ Facts []json.RawMessage }
	if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), &result); err != nil || len(result.Facts) != 4 {
		t.Fatal("catch-up lost a fact", len(result.Facts), err)
	}
}

type channelWriteRecorder struct{ *httptest.ResponseRecorder }

func (channelWriteRecorder) SetWriteDeadline(time.Time) error { return nil }
