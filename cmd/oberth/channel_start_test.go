package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestChannelFirstStartSkipsHistoryAndKeepsOpenHold(t *testing.T) {
	for _, open := range []bool{false, true} {
		t.Run(fmt.Sprint("open=", open), func(t *testing.T) {
			f := newHeldStatusFixture(t)
			seedChannelStartHistory(t, f, open)
			end, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
			if err != nil {
				t.Fatal(err)
			}
			a, diagnostic := boundMCPApplication(t, f.svc.Bindings())
			a.config.Transport = channelArrivalTransport(t, f, a.config.Transport)
			decoder, stop := channelCommandPeer(t, a)
			if open {
				checkChannelRealFact(t, decoder, f, "held")
			}
			var frame struct {
				Params struct {
					Content string
					Meta    map[string]string
				}
			}
			if err := decoder.Decode(&frame); err != nil || frame.Params.Meta["kind"] != "publication.failed" || frame.Params.Meta["event_id"] != fmt.Sprint(end.LatestID+1) || frame.Params.Meta["sequence"] != fmt.Sprint(1+boolInt(open)) {
				t.Fatal("first start replayed history, repeated a hold or lost the arrival", frame, err)
			}
			stop()
			checkChannelSkipNote(t, a, diagnostic, end.LatestID)
		})
	}
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func channelArrivalTransport(t *testing.T, f *heldStatusFixture, transport http.RoundTripper) http.RoundTripper {
	t.Helper()
	var once sync.Once
	return testTransport(func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var req apicontract.MCPRequest
		var params struct {
			Name      string
			Arguments apicontract.EventsWaitArgs
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(req.Params, &params)
		if req.Method == "tools/call" && params.Name == "events_wait" && !params.Arguments.Snapshot {
			once.Do(func() {
				event := stateport.EventWrite{Event: model.AgentEvent{Kind: "publication.failed", Repo: f.run.Repo, RunID: f.run.ID, At: f.owner.c.clock.Now()}, Dedupe: "invented-start-arrival"}
				if err := f.owner.c.store.RecordEvents(t.Context(), []stateport.EventWrite{event}); err != nil {
					t.Error(err)
				}
			})
		}
		return transport.RoundTrip(r)
	})
}

func seedChannelStartHistory(t *testing.T, f *heldStatusFixture, open bool) {
	t.Helper()
	history := make([]stateport.EventWrite, 360)
	for i := range history {
		kind := []string{"run.finished", "publication.failed", "run.held"}[i%3]
		data, _ := json.Marshal(model.HeldNotice{NodeID: "node", HeldSince: f.owner.c.clock.Now().Add(-time.Hour)})
		history[i] = stateport.EventWrite{Event: model.AgentEvent{Kind: kind, Repo: f.run.Repo, RunID: f.run.ID, At: f.owner.c.clock.Now().Add(-time.Hour), Data: data}, Dedupe: fmt.Sprint("invented-history-", i)}
	}
	if err := f.owner.c.store.RecordEvents(t.Context(), history); err != nil {
		t.Fatal(err)
	}
	if open {
		f.observe(t)
		h := channelCurrentNotice(t, f)
		if err := f.svc.Held(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	} else {
		f.config.Pods.(*argofake.Pods).Object.Status.ContainerStatuses = nil
	}
}

func TestChannelFirstStartPrunedHoldObservation(t *testing.T) {
	f := newHeldStatusFixture(t)
	seedChannelStartHistory(t, f, true)
	before, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	cutoff := f.owner.c.clock.Now().Add(time.Second)
	if err := f.owner.c.store.RetainEvents(t.Context(), cutoff, cutoff); err != nil {
		t.Fatal(err)
	}
	after, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{Limit: 1})
	if err != nil || len(after.Events) != 0 || after.LatestID != before.LatestID {
		t.Fatal("fixture did not prune held history while retaining the cursor", after, err)
	}
	a, diagnostic := boundMCPApplication(t, f.svc.Bindings())
	a.config.Transport = channelArrivalTransport(t, f, a.config.Transport)
	decoder, stop := channelCommandPeer(t, a)
	checkChannelStartEvent(t, decoder, channelStartEvent{"run.held", before.LatestID, 1})
	checkChannelStartEvent(t, decoder, channelStartEvent{"publication.failed", before.LatestID + 1, 2})
	stop()
	checkChannelSkipNote(t, a, diagnostic, before.LatestID)
}

func checkChannelSkipNote(t *testing.T, a application, diagnostic *bytes.Buffer, end int64) {
	t.Helper()
	if got, want := diagnostic.String(), fmt.Sprintf("Channel history through event %d skipped\n", end); got != want {
		t.Fatal("missing single skipped-history note", got, want)
	}
	data, err := os.ReadFile(filepath.Join(a.base, "pinned", "channel.json"))
	var cursor struct {
		EventID int64 `json:"event_id"`
	}
	if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.EventID <= end {
		t.Fatal("known startup did not persist its watched arrival", cursor, err)
	}
}

func channelCurrentNotice(t *testing.T, f *heldStatusFixture) model.HeldNotice {
	t.Helper()
	holds, err := f.published().LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal("missing current native hold", holds, err)
	}
	h := holds[0].HeldNotice
	h.OpenBy = f.owner.c.clock.Now().Add(30 * time.Minute)
	h.SecondsAfterOpen = 1800
	return h
}
