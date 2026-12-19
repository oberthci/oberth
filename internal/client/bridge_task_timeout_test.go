package client

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestBridgeTaskGetKeepsReleasedTransportLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now //nolint:forbidigo // synctest supplies the clock.
		start := now()
		cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
			req := readBridgeRequest(r)
			if req.Method != "tasks/get" {
				return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}}), nil
			}
			deadline, ok := r.Context().Deadline()
			if !ok || deadline.Sub(start) != 75*time.Second {
				t.Errorf("released transport deadline changed: %s", deadline.Sub(start))
			}
			<-r.Context().Done()
			return nil, r.Context().Err()
		}))
		cfg.Config.Now = now
		p := newBridgePeer(t, cfg)
		p.send("quiet", "tasks/get", map[string]any{"taskId": "observer"})
		if _, ok := <-p.frames; !ok {
			t.Fatal("bridge stopped without a reply", <-p.done)
		}
		if elapsed := now().Sub(start); elapsed != 75*time.Second {
			t.Fatalf("quiet transport expired at %s", elapsed)
		}
	})
}
