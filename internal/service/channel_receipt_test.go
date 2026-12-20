package service_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// The bridge completes initialization. Its first journal push cannot be written.
type closedChannelHost struct{ io.Writer }

func (w closedChannelHost) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("notifications/claude/channel")) {
		return 0, io.ErrClosedPipe
	}
	return w.Writer.Write(p)
}

func TestChannelJournalHostWriteFailure(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	f.holds.setLive(runID, nil)
	who := workerCaller()
	who.CredentialID = "channel-proof"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	subscribed := make(chan struct{}, 2)
	acks := make(chan int, 5)
	rt := channelReceiptTransport(apifake.BridgeLeaseHandler(server.Handler()), subscribed, acks)
	peer := measuredChannelPeer(t, rt, f.c.Now, func(w io.Writer) io.Writer { return closedChannelHost{w} })
	select {
	case <-subscribed:
	case err := <-peer.done:
		t.Fatal("bridge stopped at bootstrap", err)
	}
	f.holds.setLive(runID, []model.LiveHold{h})
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
		t.Fatal(err)
	}
	err := <-peer.done
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected failed push, got %v", err)
	}
	if people, err := db.HoldParticipants(t.Context(), channelHoldAction(t, db, h.HeldNotice)); err != nil || len(people) != 0 {
		t.Fatal("a failed push told somebody", people, err)
	}
	got := selectedHoldStats(t, f)
	var paths []string
	for _, a := range got.Holds[0].Actions {
		if a.Action == "told" {
			paths = append(paths, a.Delivery)
		}
	}
	t.Logf("host write: %v, acknowledgment requests=%d, run_hold_stats deliveries=%v", err, len(acks), paths)
	if len(acks) != 0 {
		t.Fatal("unexpected acknowledgment")
	}
	if len(paths) != 0 {
		t.Error("told without a successful push", paths)
	}
}

func channelReceiptTransport(handler http.Handler, subscribed chan<- struct{}, acks chan<- int) http.RoundTripper {
	return reviewAddressTransport(func(r *http.Request) (*http.Response, error) {
		p, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(bytes.NewReader(p))
		var req struct {
			Params struct {
				Name      string
				Arguments apicontract.EventsWaitArgs
			}
		}
		if err := json.Unmarshal(p, &req); err != nil {
			return nil, err
		}
		if req.Params.Name == "events_wait" {
			if n := len(req.Params.Arguments.ChannelHoldReceipts); n > 0 {
				acks <- n
			}
			if !req.Params.Arguments.Snapshot {
				subscribed <- struct{}{}
			}
		}
		w := channelWriteRecorder{httptest.NewRecorder()}
		handler.ServeHTTP(w, r)
		return w.Result(), nil
	})
}
