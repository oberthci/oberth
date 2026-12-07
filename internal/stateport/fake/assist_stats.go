package fake

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) AssistStats(ctx context.Context, q stateport.AssistStatsFilter) (model.AssistStats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := model.AssistStats{Since: q.Since, Until: q.Until, RowCap: stateport.AssistStatsRowCap}
	if err := f.before(ctx, "AssistStats", false); err != nil {
		return out, err
	}
	facts, capped := f.statsFacts(q)
	out.Partial = capped
	err := f.statsAudits(q, facts)
	if err != nil {
		return out, err
	}
	out.CoveredThrough, out.RefusalsSince = stateport.AssistStatsCoverage(facts)
	out.Totals, out.Repositories = stateport.AggregateAssistStats(facts)
	return out, nil
}

func (f *Runs) statsFacts(q stateport.AssistStatsFilter) ([]stateport.AssistStatsRun, bool) {
	capped := false
	facts := []stateport.AssistStatsRun{}
	for _, r := range f.data.runs {
		at := r.CreatedAt
		if r.StartedAt != nil {
			at = *r.StartedAt
		}
		if (!r.Origin.AssistRequested && !r.Origin.HasAssistance()) || !visibleRun(q.Repositories, r.Repo) || at.Before(q.Since) || !at.Before(q.Until) {
			continue
		}
		facts = append(facts, stateport.AssistStatsRun{Run: r.Clone(), Cycles: r.Assistance.Clone().Cycles, Nodes: statsCycleNodes(f.data.native[r.ID].Stored, r.Assistance.Cycles)})
	}
	slices.SortFunc(facts, newestStatsRun)
	if len(facts) >= stateport.AssistStatsRowCap {
		capped = true
		facts = facts[:stateport.AssistStatsRowCap]
	}
	return facts, capped
}

func (f *Runs) statsAudits(q stateport.AssistStatsFilter, facts []stateport.AssistStatsRun) error {
	ids := map[string]int{}
	for i, v := range facts {
		ids[v.Run.ID] = i
	}
	for _, row := range f.data.audits {
		if _, ok := ids[row.ResourceID]; !ok || row.Action != "run.assist" || !f.auditVisible(row, q.Repositories) {
			continue
		}
		var a stateport.AssistStatsAudit
		if err := json.Unmarshal([]byte(row.Details), &a.HoldAudit); err != nil {
			return err
		}
		a.ID, a.At = row.ID, row.CreatedAt
		if i, ok := ids[row.ResourceID]; ok {
			facts[i].Audits = append(facts[i].Audits, a)
		}
	}
	return nil
}

func newestStatsRun(a, b stateport.AssistStatsRun) int {
	at, bt := a.Run.StartedAt, b.Run.StartedAt
	if at == nil {
		at = &a.Run.CreatedAt
	}
	if bt == nil {
		bt = &b.Run.CreatedAt
	}
	if order := bt.Compare(*at); order != 0 {
		return order
	}
	if a.Run.Sequence > b.Run.Sequence {
		return -1
	}
	if a.Run.Sequence < b.Run.Sequence {
		return 1
	}
	return 0
}

func statsCycleNodes(nodes []stateport.Node, cycles []model.AssistCycle) []stateport.Node {
	ids := map[string]bool{}
	for _, c := range cycles {
		ids[c.NodeID] = true
	}
	out := []stateport.Node{}
	for _, n := range nodes {
		if ids[n.NodeID] {
			out = append(out, n)
		}
	}
	return out
}
