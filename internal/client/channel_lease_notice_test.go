package client

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestChannelNoticeNamesTheMissingLease(t *testing.T) {
	b, _ := firstChannelBridge(t, false)
	b.stopChannel(publicerr.New(publicerr.Forbidden, apicontract.AgentLeaseRequiredReason, "authored text", nil))
	notices := channelNotices(t, b)
	want := "Channel stopped: it needs an agent lease. Run sh fetch-oberth --force, restart it, then use channel_catch_up with the last received event_id."
	if len(notices) != 1 || notices[0].Content != want || notices[0].Meta["kind"] != "channel_stopped" {
		t.Fatal(notices)
	}
}
