package client

import (
	"bytes"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestChannelDiscoveryStartsOneWatchAfterListing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := fake.Bindings()
		handler, reads, entered := channelHandshakeHandler(t)
		b.EventsWait.Handler = handler
		cfg := bridgeProfile(t, streamingTransport(server(t, b)))
		cfg.Channel = true
		seedChannelCursor(t, cfg)
		p := newBridgePeer(t, cfg)
		meta := hostMeta()
		meta["_meta"].(map[string]any)[apicontract.ClientInfoMeta] = map[string]any{"name": "Claude Code", "version": "fixture"}
		p.hostSend("discover", "server/discover", meta)
		if data := p.frame(); !bytes.Contains(data, []byte(`"supportedVersions":["`+apicontract.ProtocolVersion+`"]`)) || !bytes.Contains(data, []byte(`"claude/channel":{}`)) || reads.Load() != 0 {
			t.Fatal("channel discovery failed", string(data))
		}
		assertChannelToolListing(t, p)
		if data := p.frame(); !bytes.Contains(data, []byte(`"method":"notifications/claude/channel"`)) {
			t.Fatal(string(data))
		}
		<-entered
		p.listen("listen", map[string]any{"toolsListChanged": true})
		if ack := p.frame(); !bytes.Contains(ack, []byte("notifications/subscriptions/acknowledged")) {
			t.Fatal(string(ack))
		}
		p.hostSend(nil, "notifications/cancelled", map[string]any{"requestId": "listen"})
		p.hostSend("again", "server/discover", meta)
		_ = p.frame()
		assertChannelToolListing(t, p)
		p.send(nil, "notifications/initialized", nil)
		synctest.Wait()
		if reads.Load() != 3 {
			t.Fatal("duplicate watches", reads.Load())
		}
	})
}
