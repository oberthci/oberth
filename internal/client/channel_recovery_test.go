package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

type channelJournal struct {
	t      *testing.T
	mu     sync.Mutex
	events []model.AgentEvent
	holds  []model.AgentEvent
}

func (j *channelJournal) appendEvent(id int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.events = append(j.events, model.AgentEvent{ID: id, Kind: "run.finished", RunID: "invented-run", Data: json.RawMessage(`{"result":"failed"}`)})
}

func (j *channelJournal) Prepare(_ context.Context, c apicontract.Caller, q apicontract.EventsWaitArgs) (apicontract.Call[apicontract.EventResult], error) {
	if !q.Own || c.Actor.Identity != "operator" || q.AfterID == nil && !q.Snapshot {
		j.t.Error("channel lost its authenticated scope or cursor", q, c.Actor.Identity)
	}
	return func(ctx context.Context) (apicontract.EventResult, error) {
		page := j.page(q)
		if len(page.Events) == 0 && !q.Snapshot {
			<-ctx.Done()
			return apicontract.EventResult{}, ctx.Err()
		}
		result := apicontract.EventResult{EventPage: page}
		if q.Snapshot && q.AfterID == nil {
			result.OpenHolds = j.holds
		}
		return result, nil
	}, nil
}

func startChannelPeer(t *testing.T, cfg BridgeConfig) *bridgePeer {
	t.Helper()
	p := newBridgePeer(t, cfg)
	p.send(1, "initialize", map[string]any{"protocolVersion": "2025-11-25"})
	p.frame()
	p.send(nil, "notifications/initialized", nil)
	return p
}

func TestChannelRestartOfflineFactsAndCatchUp(t *testing.T) {
	j := &channelJournal{t: t}
	j.appendEvent(1)
	j.appendEvent(2)
	bindings := fake.Bindings()
	bindings.EventsWait.Handler = j
	bindings.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{}
	cfg := bridgeProfile(t, streamingTransport(server(t, bindings)))
	cfg.Channel = true
	seedChannelCursor(t, cfg)
	first := startChannelPeer(t, cfg)
	channelSummaryFrame(t, first, 2, channelCursor{Sequence: 1})
	stopChannelPeer(t, first)
	// Facts arrive while the channel process is stopped.
	j.appendEvent(3)
	j.appendEvent(4)
	second := startChannelPeer(t, cfg)
	channelSummaryFrame(t, second, 2, channelCursor{EventID: 2, Sequence: 2})
	assertChannelToolListing(t, second)
	recovered := recoverChannelFacts(t, second, 2, []string{"3", "4"})
	if recovered.NextEventID != 4 {
		t.Fatal("wrong catch-up cursor", recovered.NextEventID)
	}
	stopChannelPeer(t, second)
	data, err := ReadPrivate(filepath.Join(cfg.Base, cfg.Profile, "channel.json"))
	var cursor channelCursor
	if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.EventID != 4 || cursor.Sequence != 2 {
		t.Fatal("catch-up moved the push cursor or disk state was lost", cursor, err)
	}
	j.appendEvent(5)
	third := startChannelPeer(t, cfg)
	channelSummaryFrame(t, third, 1, channelCursor{EventID: 4, Sequence: 3})
}

func TestChannelCatchUpDrainsPages(t *testing.T) {
	j := &channelJournal{t: t}
	for i := range 205 {
		j.appendEvent(int64(i + 1))
	}
	bindings := fake.Bindings()
	bindings.EventsWait.Handler = j
	cfg := bridgeProfile(t, streamingTransport(server(t, bindings)))
	remote, err := bridgeClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	b := bridge{client: remote}
	result, err := b.channelCatchUp(t.Context(), 0)
	if err != nil || len(result.Facts) != 205 || result.HasMore || result.NextEventID != 205 {
		t.Fatal("one catch-up call lost a page", len(result.Facts), result.NextEventID, err)
	}
}

func TestChannelCursorPrivateAndExclusive(t *testing.T) {
	cfg := bridgeProfile(t, nil)
	disk, err := openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := openChannelDisk(cfg); err == nil {
		other.close()
		t.Fatal("second process acquired the same cursor")
	}
	if err := disk.save(channelCursor{EventID: 7, Sequence: 3}); err != nil {
		t.Fatal(err)
	}
	disk.close()
	path := filepath.Join(cfg.Base, cfg.Profile, "channel.json")
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if unsafe, err := openChannelDisk(cfg); err == nil {
		unsafe.close()
		t.Fatal("public cursor accepted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivate(path, []byte(`{"event_id":-1}`)); err != nil {
		t.Fatal(err)
	}
	if invalid, err := openChannelDisk(cfg); err == nil {
		invalid.close()
		t.Fatal("corrupt cursor was reset, replaying facts")
	}
}

func TestChannelUncertainWriteIsRecoveredFromRecord(t *testing.T) {
	cfg := bridgeProfile(t, nil)
	disk, err := openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := bridge{ctx: ctx, backgroundCtx: ctx, cancel: cancel, out: shortBridgeOutput{}, channelDisk: disk}
	page := apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{{ID: 1, Kind: "run.held", RunID: "invented-run"}}, NextAfterID: 1}}
	if err := b.pushEvents(page); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal("write uncertainty not reported", err)
	}
	disk.close()
	disk, err = openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.close()
	b.channelDisk = disk
	if disk.cursor.EventID != 1 || disk.cursor.Sequence != 1 {
		t.Fatal("uncertain push was not reserved", disk.cursor)
	}
	if err := b.pushEvents(page); err != nil {
		t.Fatal("reserved push was repeated", err)
	}
}

func stopChannelPeer(t *testing.T, p *bridgePeer) {
	t.Helper()
	if err := p.input.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-p.done; err != nil {
		t.Fatal(err)
	}
}

func assertChannelToolListing(t *testing.T, p *bridgePeer) {
	t.Helper()
	p.send("list", "tools/list", nil)
	var listing struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if err := json.Unmarshal(p.frame(), &listing); err != nil || len(listing.Result.Tools) != 2 || listing.Result.Tools[0].Name != "channel_catch_up" || listing.Result.Tools[1].Name != "channel_reply" {
		t.Fatal("channel offers another tool", listing, err)
	}
}

func recoverChannelFacts(t *testing.T, p *bridgePeer, after int64, ids []string) channelHistory {
	t.Helper()
	p.tool("recover", "channel_catch_up", map[string]any{"event_id": after}, nil)
	var reply struct {
		ID     string
		Result struct{ Content []struct{ Text string } }
	}
	if err := json.Unmarshal(p.frame(), &reply); err != nil || reply.ID != "recover" || len(reply.Result.Content) != 1 {
		t.Fatal(reply, err)
	}
	var recovered channelHistory
	if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), &recovered); err != nil {
		t.Fatal(err)
	}
	if len(recovered.Facts) != len(ids) {
		t.Fatal("dropped pushes not recovered", len(recovered.Facts))
	}
	for i, id := range ids {
		if recovered.Facts[i].Meta["event_id"] != id {
			t.Fatal("incorrect recovered fact", recovered.Facts[i])
		}
	}
	return recovered
}

func channelSummaryFrame(t *testing.T, p *bridgePeer, count int, cursor channelCursor) {
	t.Helper()
	var wire struct {
		Method string
		Params channelNotice
	}
	if err := json.Unmarshal(p.frame(), &wire); err != nil || wire.Method != "notifications/claude/channel" || wire.Params.Content != fmt.Sprintf(`%d older facts; channel_catch_up {"event_id":%d}`, count, cursor.EventID) || wire.Params.Meta["sequence"] != strconv.FormatUint(cursor.Sequence, 10) {
		t.Fatal("missing summary", wire, err)
	}
}

func (j *channelJournal) page(q apicontract.EventsWaitArgs) model.EventPage {
	j.mu.Lock()
	defer j.mu.Unlock()
	if q.AfterID == nil {
		end := int64(0)
		if len(j.events) > 0 {
			end = j.events[len(j.events)-1].ID
		}
		return model.EventPage{NextAfterID: end, LatestID: end}
	}
	page := model.EventPage{Events: []model.AgentEvent{}, NextAfterID: *q.AfterID}
	for _, e := range j.events {
		page.LatestID = e.ID
		if e.ID <= *q.AfterID {
			continue
		}
		if q.Limit > 0 && len(page.Events) == q.Limit {
			page.HasMore = true
			break
		}
		page.Events = append(page.Events, e)
		page.NextAfterID = e.ID
	}
	return page
}
