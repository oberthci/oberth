package client

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (b *bridge) startChannelAtEnd() error {
	page, err := b.client.ReadEvents(b.backgroundCtx, apicontract.EventsWaitArgs{Own: true, Snapshot: true, Kinds: CIFactKinds()})
	if err != nil {
		return err
	}
	end := page.NextAfterID
	facts, err := b.channelOpenHolds(end)
	if err != nil {
		return err
	}
	// Save the boundary before any output, so an interrupted bootstrap cannot
	// resume inside the skipped history. Initial holds retain their journal IDs.
	if err := b.channelDisk.save(channelCursor{EventID: end}); err != nil {
		return err
	}
	slices.SortFunc(facts, func(a, b model.AgentEvent) int { return cmp.Compare(a.ID, b.ID) })
	for _, e := range facts {
		if err := b.pushChannelFact(e); err != nil {
			return err
		}
	}
	return nil
}

func (b *bridge) channelOpenHolds(end int64) ([]model.AgentEvent, error) {
	facts := []model.AgentEvent{}
	args := apicontract.RunListArgs{Own: true, Held: true, Limit: 100}
	for {
		var page apicontract.RunPage
		if err := b.client.Invoke(b.backgroundCtx, "run_list", args, &page); err != nil {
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
	if err := b.client.Invoke(b.backgroundCtx, "run_hold_list", apicontract.RunHoldListArgs{ID: run.ID}, &holds); err != nil {
		return nil, err
	}
	if slices.ContainsFunc(holds.Holds, func(h model.LiveHold) bool { return h.AvailabilityUnknown }) {
		return nil, publicerr.New(publicerr.Unavailable, model.AssistanceHoldUnknown, model.HoldRetryRemedy, nil)
	}
	run.Holds = holds.Holds
	facts := map[string]model.AgentEvent{}
	args := apicontract.EventsWaitArgs{Own: true, Snapshot: true, AfterID: new(int64(0)), RunIDs: []string{run.ID}, Kinds: []string{"run.held"}, Limit: 200}
	for *args.AfterID < end {
		page, err := b.client.ReadEvents(b.backgroundCtx, args)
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
