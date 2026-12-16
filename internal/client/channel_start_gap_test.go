package client

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestChannelRestartReportsEntirelyPrunedHistory(t *testing.T) {
	for _, paged := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "filtered-pages"}[paged], func(t *testing.T) {
			bindings := fake.Bindings()
			bindings.EventsWait.Handler = channelPrunedHistory(t, paged)
			bindings.RunList.Handler = firstChannelRunHandler(t, false)
			b, _ := channelBootstrapBridge(t, bindings)
			if err := b.channelDisk.save(channelCursor{EventID: 600, Sequence: 7}); err != nil {
				t.Fatal(err)
			}
			if err := b.startChannelAtEnd(); err != nil {
				t.Fatal(err)
			}
			notices := channelNotices(t, b)
			if len(notices) != 1 || notices[0].Meta["kind"] != "history_gap" || notices[0].Meta["sequence"] != "8" || notices[0].Meta["next_command"] != `channel_catch_up {"event_id":600}` {
				t.Fatal("restart silently skipped pruned history", notices)
			}
			if b.channelDisk.cursor != (channelCursor{EventID: 900, Sequence: 8, GapThrough: 800}) {
				t.Fatal("pruning boundary was not reserved", b.channelDisk.cursor)
			}
			if err := b.startChannelAtEnd(); err != nil || len(channelNotices(t, b)) != 0 {
				t.Fatal("restart repeated the pruning notice", err)
			}
		})
	}
}

func channelPrunedHistory(t *testing.T, paged bool) *fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult] {
	t.Helper()
	h := &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{}
	h.Run = func(context.Context) (apicontract.EventResult, error) {
		inputs, _, _ := h.Observed()
		q := inputs[len(inputs)-1]
		page := model.EventPage{LatestID: 900, NextAfterID: 900}
		if q.AfterID != nil && *q.AfterID < 800 {
			page.Gap, page.PrunedThroughID = true, 800
			if paged {
				page.NextAfterID, page.HasMore = 800, true
			}
		}
		return apicontract.EventResult{EventPage: page}, nil
	}
	return h
}
