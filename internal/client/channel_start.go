package client

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func (b *bridge) startChannelAtEnd() error {
	page, err := b.client.ReadEvents(b.backgroundCtx, apicontract.EventsWaitArgs{Own: true, Snapshot: true, Kinds: model.CIFactKinds()})
	if err != nil {
		return err
	}
	end := page.NextAfterID
	facts, err := b.channelOpenHolds(end)
	if err != nil {
		return err
	}
	// Save the boundary before any output, so an interrupted bootstrap cannot
	// resume inside the skipped history. Retained holds keep their journal IDs;
	// holds missing from history use this snapshot boundary.
	if err := b.channelDisk.save(channelCursor{EventID: end}); err != nil {
		return err
	}
	sort.Slice(facts, func(i, j int) bool { return facts[i].ID < facts[j].ID })
	for _, e := range facts {
		if err := b.pushChannelFact(e); err != nil {
			return err
		}
		b.rememberChannelSnapshotHold(e, end)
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
		b.channelHoldSkipped(run.ID)
		return nil, nil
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
		page, err := b.client.ReadEvents(b.backgroundCtx, args)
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

func (b *bridge) channelHoldSkipped(runID string) {
	if b.config.Diagnostic != nil {
		_, _ = fmt.Fprintf(b.config.Diagnostic, "Run %q: hold observation unavailable; skipped\n", runID)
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
