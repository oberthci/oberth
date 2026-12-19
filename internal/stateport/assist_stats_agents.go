package stateport

import (
	"cmp"
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/model"
)

// statsAgentKey keeps the authenticated identity beside the caller's own
// unverified label: one identity cannot add to another identity's rows.
type statsAgentKey struct{ actor, agent string }

// agentHolds attributes one run's holds to the agent label of each claim, exec
// or resume receipt, so agents that share one identity stay apart. Resumed
// credits the first accepted resume that cycleAudits selected for each hold.
func (a *assistAccumulator) agentHolds(ctx context.Context, f AssistStatsRun, resumes map[statsCycleKey]AssistStatsAudit) error {
	opened := map[statsAgentKey]map[statsCycleKey]bool{}
	for _, v := range f.Audits {
		if err := ctx.Err(); err != nil {
			return err
		}
		agent, key, ok := agentHoldAction(v)
		if !ok {
			continue
		}
		if opened[agent] == nil {
			opened[agent] = map[statsCycleKey]bool{}
		}
		opened[agent][key] = true
	}
	for agent, holds := range opened {
		a.agent(agent).Opened += len(holds)
	}
	for _, v := range resumes {
		if count := a.auditAgent(v); count != nil {
			count.Resumed++
		}
	}
	return nil
}

// agentHoldAction selects accepted claim, exec and resume receipts with a participant.
func agentHoldAction(v AssistStatsAudit) (statsAgentKey, statsCycleKey, bool) {
	if v.RefusalReason != "" || v.Participant == nil || v.Cycle == nil {
		return statsAgentKey{}, statsCycleKey{}, false
	}
	switch v.Cycle.Operation {
	case "claim", "exec", "resume":
	default:
		return statsAgentKey{}, statsCycleKey{}, false
	}
	agent := statsAgent(*v.Participant)
	return agent, statsCycleKey{v.NodeID, v.PodUID, v.Cycle.NativeUID, v.Cycle.Generation}, agent.actor != ""
}

// statsAgent keeps a caller without a label under its identity.
func statsAgent(p model.HoldParticipant) statsAgentKey {
	return statsAgentKey{p.Actor, cmp.Or(p.Label, p.Actor)}
}

// auditAgent is the counter of the audit's participant, nil without one.
func (a *assistAccumulator) auditAgent(v AssistStatsAudit) *model.AssistAgentCount {
	if v.Participant == nil || v.Participant.Actor == "" {
		return nil
	}
	return a.agent(statsAgent(*v.Participant))
}

func (a *assistAccumulator) agent(key statsAgentKey) *model.AssistAgentCount {
	if a.agents[key] == nil {
		a.agents[key] = &model.AssistAgentCount{Agent: key.agent, Actor: key.actor}
	}
	return a.agents[key]
}

func (a *assistAccumulator) mergeAgents(v *assistAccumulator) {
	for key, count := range v.agents {
		sum := a.agent(key)
		sum.Opened += count.Opened
		sum.Resumed += count.Resumed
		sum.Passed += count.Passed
	}
}

func (a *assistAccumulator) agentResult() []model.AssistAgentCount {
	out := []model.AssistAgentCount{}
	for _, count := range a.agents {
		out = append(out, *count)
	}
	slices.SortFunc(out, func(a, b model.AssistAgentCount) int {
		return cmp.Or(cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Actor, b.Actor))
	})
	return out
}
