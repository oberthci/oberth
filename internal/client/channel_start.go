package client

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (b *bridge) startChannelAtEnd() error {
	var page apicontract.EventResult
	err := b.channelRead(func() error {
		var err error
		page, err = b.client.ReadEvents(b.backgroundCtx, apicontract.EventsWaitArgs{Own: true, Snapshot: true, Kinds: CIFactKinds()})
		return err
	})
	if err != nil {
		return err
	}
	end := page.NextAfterID
	after := b.channelDisk.cursor.EventID
	older := 0
	var lostThrough int64
	if b.channelDisk.saved {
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
	sort.Slice(facts, func(i, j int) bool { return facts[i].ID < facts[j].ID })
	for _, e := range facts {
		if err := b.pushChannelFact(e); err != nil {
			return err
		}
	}
	if older > 0 {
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
	return nil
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
			page, err = b.client.ReadEvents(b.backgroundCtx, apicontract.EventsWaitArgs{Own: true, Snapshot: true, Kinds: CIFactKinds(), AfterID: new(after), Limit: 200})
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
	facts := map[string]model.AgentEvent{}
	args := apicontract.EventsWaitArgs{Own: true, Snapshot: true, AfterID: new(int64(0)), RunIDs: []string{run.ID}, Kinds: []string{"run.held"}, Limit: 200}
	for *args.AfterID < end {
		var page apicontract.EventResult
		err := b.channelRead(func() error { var err error; page, err = b.client.ReadEvents(b.backgroundCtx, args); return err })
		if err != nil {
			return nil, err
		}
		for _, e := range page.Events {
			if key := currentChannelHold(run, e); e.ID <= end && key != "" {
				facts[key] = e
			}
		}
		if !page.HasMore || page.NextAfterID >= end {
			break
		}
		if page.NextAfterID <= *args.AfterID {
			return nil, failure("reply", nil)
		}
		args.AfterID = new(page.NextAfterID)
	}
	out := make([]model.AgentEvent, 0, len(facts))
	for _, e := range facts {
		out = append(out, e)
	}
	return out, nil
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
		if h.BoundTo(run.ID) && h.NodeID == notice.NodeID && h.HeldSince.Equal(notice.HeldSince) {
			return h.ContinuationKey()
		}
	}
	return ""
}
