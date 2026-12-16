package client

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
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
	facts, err := b.channelOpenHolds(end)
	if err != nil {
		return err
	}
	if err := b.saveChannelStart(end, older, lostThrough); err != nil {
		return err
	}
	if !saved && end > 0 && b.config.Diagnostic != nil {
		_, _ = fmt.Fprintf(b.config.Diagnostic, "Channel history through event %d skipped\n", end)
	}
	sort.Slice(facts, func(i, j int) bool { return facts[i].ID < facts[j].ID })
	for _, e := range facts {
		if err := b.pushChannelFact(e); err != nil {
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
	// Reserve the boundary before output; initial holds retain their journal IDs.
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

func (b *bridge) channelOpenHolds(end int64) ([]model.AgentEvent, error) {
	facts := []model.AgentEvent{}
	args := apicontract.RunListArgs{Own: true, Held: true, Limit: 100}
	for {
		var page apicontract.RunPage
		if err := b.channelRead(func() error { return b.client.Invoke(b.backgroundCtx, "run_list", args, &page) }); err != nil {
			return nil, err
		}
		for _, run := range page.Runs {
			held, err := b.channelHeldEvents(run, end)
			if err != nil {
				return nil, err
			}
			facts = append(facts, held...)
		}
		if page.NextCursor == "" {
			return facts, nil
		}
		args.Before = page.NextCursor
	}
}

func (b *bridge) channelHeldEvents(run apicontract.RunRecord, end int64) ([]model.AgentEvent, error) {
	// The hold list retains unknown entries omitted from the run projection.
	var holds apicontract.HoldPage
	if err := b.channelRead(func() error {
		return b.client.Invoke(b.backgroundCtx, "run_hold_list", apicontract.RunHoldListArgs{ID: run.ID}, &holds)
	}); err != nil {
		return nil, err
	}
	if slices.ContainsFunc(holds.Holds, func(h model.LiveHold) bool { return h.AvailabilityUnknown }) {
		return nil, publicerr.New(publicerr.Unavailable, model.AssistanceHoldUnknown, model.HoldRetryRemedy, nil)
	}
	run.Holds = holds.Holds
	facts := channelHoldSnapshot(run, end)
	if err := b.channelHoldHistory(run, end, facts); err != nil {
		return nil, err
	}
	out := make([]model.AgentEvent, 0, len(facts))
	for _, e := range facts {
		// Retained events after the startup boundary belong to the standing watch.
		if e.ID <= end {
			out = append(out, e)
		}
	}
	return out, nil
}

func (b *bridge) channelHoldHistory(run apicontract.RunRecord, end int64, facts map[string]model.AgentEvent) error {
	args := apicontract.EventsWaitArgs{Own: true, Snapshot: true, AfterID: new(int64(0)), RunIDs: []string{run.ID}, Kinds: []string{"run.held"}, Limit: 200}
	through := end
	for {
		var page apicontract.EventResult
		err := b.channelRead(func() error { var err error; page, err = b.client.ReadEvents(b.backgroundCtx, args); return err })
		if err != nil {
			return err
		}
		// Freeze the first history snapshot, including entries journaled after the
		// original startup boundary. Later arrivals cannot extend this scan.
		if *args.AfterID == 0 {
			through = max(end, page.LatestID)
		}
		for _, e := range page.Events {
			if key := currentChannelHold(run, e); key != "" {
				facts[key] = e
			}
		}
		if !page.HasMore || page.NextAfterID >= through {
			return nil
		}
		if page.NextAfterID <= *args.AfterID {
			return failure("reply", nil)
		}
		args.AfterID = new(page.NextAfterID)
	}
}

// Seed from current observations so pruning cannot hide an open hold. A retained
// journal entry replaces the snapshot's cursor without changing hold selection.
func channelHoldSnapshot(run apicontract.RunRecord, end int64) map[string]model.AgentEvent {
	facts := map[string]model.AgentEvent{}
	for _, h := range run.Holds {
		data, _ := json.Marshal(h.HeldNotice)
		e := model.AgentEvent{ID: end, RunID: run.ID, Kind: "run.held", Data: data}
		if key := currentChannelHold(run, e); key != "" {
			facts[key] = e
		}
	}
	return facts
}

// Own event projections retain the native node and hold-entry time, without
// authored step names or private helper identity.
func currentChannelHold(run apicontract.RunRecord, e model.AgentEvent) string {
	var notice model.HeldNotice
	if json.Unmarshal(e.Data, &notice) != nil {
		return ""
	}
	for _, h := range run.Holds {
		if h.Reason == model.HoldClosedReason || h.Reason == model.HoldReleasedReason {
			continue
		}
		if h.BoundTo(run.ID) && channelHoldIdentityFor(run.ID, h.HeldNotice) == channelHoldIdentityFor(run.ID, notice) {
			return h.ContinuationKey()
		}
	}
	return ""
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
	var h model.HeldNotice
	if e.Kind != "run.held" || json.Unmarshal(e.Data, &h) != nil {
		return channelHoldIdentity{}, false
	}
	return channelHoldIdentityFor(e.RunID, h), true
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
