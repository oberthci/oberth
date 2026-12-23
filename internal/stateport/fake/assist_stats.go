package fake

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (f *Runs) AssistStats(ctx context.Context, q stateport.AssistStatsFilter) (model.AssistStats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := model.AssistStats{Since: q.Since, Until: q.Until, RowCap: stateport.AssistStatsRowCap}
	if err := f.before(ctx, "AssistStats", false); err != nil {
		return out, err
	}
	facts := f.statsFacts(q)
	err := f.statsAudits(q, facts)
	if err != nil {
		return out, err
	}
	var assisted []stateport.AssistStatsRun
	for _, f := range facts {
		if f.Run.Origin.AssistRequested || f.Run.Origin.HasAssistance() {
			assisted = append(assisted, f)
		}
	}
	out.CoveredThrough, out.RefusalsSince = stateport.AssistStatsCoverage(assisted)
	out.ParticipantsSince = stateport.ParticipantsCoverage(assisted)
	out.ParticipantsPartial = out.ParticipantsSince == nil || out.Since.Before(*out.ParticipantsSince)
	if len(assisted) > 0 {
		out.CoveredSequence = assisted[len(assisted)-1].Run.Sequence
	}
	aggregate := stateport.NewAssistStatsAccumulator(q)
	if _, err := aggregate.Add(ctx, facts); err != nil {
		return out, err
	}
	claims := f.statsClaims(ctx, q)
	out.Claims = claims
	out.Totals, out.Repositories = aggregate.Result()
	aggregate.AddHistory(&out)
	return out, ctx.Err()
}

func (f *Runs) statsClaims(ctx context.Context, q stateport.AssistStatsFilter) *model.ClaimStats {
	claims := stateport.NewClaimStats()
	upstreams := []string{}
	for _, repo := range q.Repositories {
		upstreams = append(upstreams, strings.SplitN(repo, "/", 2)[0])
	}
	scope := stateport.IssueScope{Upstreams: q.Repositories}
	ends := f.statsClaimRunEnds(ctx, q.Until)
	for _, issue := range f.data.issues {
		visible := issueInScope(issue, scope) || issue.Repo == "" && slices.Contains(upstreams, issue.Upstream)
		if issue.State != model.IssueOpen || issue.Lock == nil || !visible {
			continue
		}
		observed := f.data.withIssueWork(ctx, issue, scope, q.Until)
		if !stateport.ObserveClaimStats(&claims, *observed.Lock, q.Until, stateport.ClaimRunEnd(ends, issue.ID)) {
			return nil
		}
	}
	return &claims
}

func (f *Runs) statsFacts(q stateport.AssistStatsFilter) []stateport.AssistStatsRun {
	facts := []stateport.AssistStatsRun{}
	for _, r := range f.data.runs {
		at := r.CreatedAt
		if r.StartedAt != nil {
			at = *r.StartedAt
		}
		if !visibleRun(q.Repositories, r.Repo) || at.Before(q.Since) || !at.Before(q.Until) || q.OnlyRun && q.RunID != "" && r.ID != q.RunID {
			continue
		}
		facts = append(facts, stateport.AssistStatsRun{Run: r.Clone(), Cycles: r.Assistance.Clone().Cycles, Nodes: statsCycleNodes(f.data.native[r.ID].Stored, r.Assistance.Cycles)})
	}
	slices.SortFunc(facts, newestStatsRun)
	return facts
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
	for _, event := range f.data.events {
		if event.Kind != string(model.EventRunHoldEnded) {
			continue
		}
		index, ok := ids[event.RunID]
		if !ok {
			continue
		}
		var end model.HoldEnd
		if err := json.Unmarshal(event.Data, &end); err != nil {
			return err
		}
		facts[index].HoldEnds = append(facts[index].HoldEnds, end)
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
	if order := bt.Round(time.Millisecond).Compare(at.Round(time.Millisecond)); order != 0 {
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

func (f *Runs) statsClaimRunEnds(ctx context.Context, now time.Time) map[int64]time.Time {
	members := []model.Issue{}
	for _, issue := range f.data.issues {
		if issue.State == model.IssueOpen && issue.Lock != nil {
			member := issue.Clone()
			observeIssueSession(ctx, member)
			members = append(members, member)
		}
	}
	ends := map[int64]time.Time{}
	for _, run := range f.data.runs {
		if run.Status != stepmodel.RunPassed && run.Status != stepmodel.RunFailed && run.Status != stepmodel.RunCancelled {
			continue
		}
		if run.FinishedAt != nil && run.FinishedAt.After(now) {
			continue
		}
		stateport.ObserveClaimRunEnd(ends, members, issueLeaseEvidence(run), run.FinishedAt)
	}
	return ends
}
