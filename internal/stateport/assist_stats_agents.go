package stateport

import (
	"cmp"
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/model"
)

// agentHolds attributes one run's holds to the agent label of each claim, exec
// or resume receipt, so agents that share one identity stay apart.
func (a *assistAccumulator) agentHolds(ctx context.Context, f AssistStatsRun) error {
	opened := map[string]map[statsCycleKey]bool{}
	resumed := map[statsCycleKey]AssistStatsAudit{}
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
		if old, seen := resumed[key]; v.Cycle.Operation == "resume" && (!seen || v.At.Before(old.At)) {
			resumed[key] = v
		}
	}
	passed := map[statsCycleKey]bool{}
	for _, c := range f.Cycles {
		passed[statsKey(c)] = c.Outcome == "passed"
	}
	for agent, holds := range opened {
		a.agent(agent).Opened += len(holds)
	}
	for key, v := range resumed {
		count := a.agent(statsAgent(*v.Participant))
		count.Resumed++
		if passed[key] {
			count.Passed++
		}
	}
	return nil
}

// agentHoldAction selects accepted claim, exec and resume receipts with a participant.
func agentHoldAction(v AssistStatsAudit) (string, statsCycleKey, bool) {
	if v.RefusalReason != "" || v.Participant == nil || v.Cycle == nil {
		return "", statsCycleKey{}, false
	}
	switch v.Cycle.Operation {
	case "claim", "exec", "resume":
	default:
		return "", statsCycleKey{}, false
	}
	agent := statsAgent(*v.Participant)
	return agent, statsCycleKey{v.NodeID, v.PodUID, v.Cycle.NativeUID, v.Cycle.Generation}, agent != ""
}

// statsAgent keeps a caller without a label under its identity.
func statsAgent(p model.HoldParticipant) string {
	if p.Label != "" {
		return p.Label
	}
	return p.Actor
}

func (a *assistAccumulator) agent(name string) *model.AssistAgentCount {
	if a.agents[name] == nil {
		a.agents[name] = &model.AssistAgentCount{Agent: name}
	}
	return a.agents[name]
}

func (a *assistAccumulator) mergeAgents(v *assistAccumulator) {
	for name, count := range v.agents {
		sum := a.agent(name)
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
	slices.SortFunc(out, func(a, b model.AssistAgentCount) int { return cmp.Compare(a.Agent, b.Agent) })
	return out
}
