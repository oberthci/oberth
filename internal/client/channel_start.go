package client

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func (b *bridge) startChannelAtEnd() error {
	var page apicontract.EventResult
	err := b.channelRead(func() error {
		var err error
		page, err = b.client.ReadEvents(b.backgroundCtx, apicontract.EventsWaitArgs{Own: true, Snapshot: true, Kinds: model.CIFactKinds()})
		return err
	})
	if err != nil {
		return err
	}
	end := page.NextAfterID
	after := b.channelDisk.cursor.EventID
	saved := b.channelDisk.saved
	older := 0
	var lostThrough int64
	if saved {
		older, lostThrough, err = b.channelOlderFacts(after, end)
		if err != nil {
			return err
		}
	}
	if err := b.saveChannelStart(end, older, lostThrough); err != nil {
		return err
	}
	if !saved && end > 0 && b.config.Diagnostic != nil {
		_, _ = fmt.Fprintf(b.config.Diagnostic, "Channel history through event %d skipped\n", end)
	}
	for _, e := range page.OpenHolds {
		if err := b.pushChannelFact(e, false); err != nil {
			return err
		}
		b.rememberChannelSnapshotHold(e, end)
	}
	return b.pushChannelHistorySummary(after, older)
}

func (b *bridge) pushChannelHistorySummary(after int64, older int) error {
	if older == 0 {
		return nil
	}
	command := fmt.Sprintf(`channel_catch_up {"event_id":%d}`, after)
	next := b.channelDisk.cursor
	next.Sequence++
	if err := b.channelDisk.save(next); err != nil {
		return err
	}
	notice := channelNotice{Content: fmt.Sprintf("%d older facts; %s", older, command), Meta: map[string]string{"kind": "history_summary", "event_id": strconv.FormatInt(next.EventID, 10), "sequence": strconv.FormatUint(next.Sequence, 10), "next_command": command}}
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/claude/channel", "params": notice})
	return b.emit(b.backgroundCtx, data)
}

func (b *bridge) saveChannelStart(end int64, older int, lostThrough int64) error {
	if older == 0 && lostThrough > 0 {
		return b.recoverChannelGap(apicontract.EventResult{EventPage: model.EventPage{Gap: true, PrunedThroughID: lostThrough, NextAfterID: end}})
	}
	// Reserve the boundary before output; initial holds share this cursor.
	next := b.channelDisk.cursor
	next.EventID = max(next.EventID, end)
	return b.channelDisk.save(next)
}

func (b *bridge) channelOlderFacts(after, end int64) (int, int64, error) {
	count := 0
	var lostThrough int64
	for after < end {
		var page apicontract.EventResult
		err := b.channelRead(func() error {
			var err error
			page, err = b.client.ReadEvents(b.backgroundCtx, apicontract.EventsWaitArgs{Own: true, Snapshot: true, Kinds: model.CIFactKinds(), AfterID: new(after), Limit: 200})
			return err
		})
		if err != nil {
			return 0, 0, err
		}
		lostThrough = max(lostThrough, page.PrunedThroughID)
		for _, e := range page.Events {
			if e.ID <= end && channelContent(e) != "" {
				count++
			}
		}
		if !page.HasMore || page.NextAfterID >= end {
			return count, lostThrough, nil
		}
		if page.NextAfterID <= after {
			return 0, 0, failure("reply", nil)
		}
		after = page.NextAfterID
	}
	return count, lostThrough, nil
}

// Own journal projections expose the native node and hold-entry time, which
// identify the same entry in the complete hold observation.
type channelHoldIdentity struct {
	run, node string
	since     time.Time
}

func channelHoldIdentityFor(run string, h model.HeldNotice) channelHoldIdentity {
	return channelHoldIdentity{run: run, node: h.NodeID, since: h.HeldSince.UTC()}
}

func channelHeldIdentity(e model.AgentEvent) (channelHoldIdentity, bool) {
	var h model.LiveHold
	if e.Kind != "run.held" || json.Unmarshal(e.Data, &h) != nil || h.AvailabilityUnknown {
		return channelHoldIdentity{}, false
	}
	return channelHoldIdentityFor(e.RunID, h.HeldNotice), true
}

func (b *bridge) rememberChannelSnapshotHold(e model.AgentEvent, end int64) {
	if e.ID != end || channelContent(e) == "" {
		return
	}
	if key, ok := channelHeldIdentity(e); ok {
		if b.channelHolds == nil {
			b.channelHolds = map[channelHoldIdentity]bool{}
		}
		b.channelHolds[key] = true
	}
}

// A helper can be observed before its held event is journaled. Remember only
// startup snapshot entries, so their later journal writes advance the cursor
// without announcing the same hold twice. This set is bounded at bootstrap.
func (b *bridge) channelSnapshotHoldSeen(e model.AgentEvent) bool {
	if len(b.channelHolds) == 0 {
		return false
	}
	key, ok := channelHeldIdentity(e)
	return ok && b.channelHolds[key]
}
