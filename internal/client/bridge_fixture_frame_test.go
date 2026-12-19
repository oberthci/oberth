package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestBridgePeerFrameBeforeEnd: a frame written before the bridge ended is
// returned before the end, however the runtime orders ready channels (#2602).
func TestBridgePeerFrameBeforeEnd(t *testing.T) {
	for range 64 {
		p := &bridgePeer{t: t, frames: make(chan json.RawMessage, 1), done: make(chan error, 1)}
		p.frames <- json.RawMessage(`{"jsonrpc":"2.0","method":"last"}`)
		close(p.frames)
		p.done <- errors.New("refused")
		close(p.done)
		data, err := p.nextFrame(time.Second)
		if err != nil || string(data) != `{"jsonrpc":"2.0","method":"last"}` {
			t.Fatalf("frame written before the end was lost: %s, %v", data, err)
		}
		if _, err := p.nextFrame(time.Second); err == nil || !strings.Contains(err.Error(), "bridge stopped: refused") {
			t.Fatalf("end after the last frame was not reported: %v", err)
		}
	}
}

// TestBridgePeerEndWithoutFrame is the control: a bridge that ends without
// writing still fails frame().
func TestBridgePeerEndWithoutFrame(t *testing.T) {
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		return nil, context.Canceled
	}))
	p := newBridgePeer(t, cfg)
	_ = p.input.Close()
	data, err := p.nextFrame(2 * time.Second)
	if err == nil || !strings.HasPrefix(err.Error(), "bridge stopped") {
		t.Fatalf("bridge end without a frame passed: %s, %v", data, err)
	}
}
