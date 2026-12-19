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
	actions := map[statsAgentKey]map[statsCycleKey]holdActivity{}
	for _, v := range f.Audits {
		if err := ctx.Err(); err != nil {
			return err
		}
		addAgentHoldAction(actions, v)
	}
	for agent, holds := range actions {
		count := a.agent(agent)
		for _, h := range holds {
			if h.picked {
				count.Opened++
			}
			if h.worked {
				count.RepairTried++
			}
			if h.submitted {
				count.PatchOrResumeTried++
			}
		}
	}
	for _, v := range resumes {
		if count := a.auditAgent(v); count != nil {
			count.Resumed++
		}
	}
	return nil
}

func addAgentHoldAction(actions map[statsAgentKey]map[statsCycleKey]holdActivity, v AssistStatsAudit) {
	if v.Participant == nil || v.Participant.Actor == "" || v.Cycle == nil {
		return
	}
	agent, key := statsAgent(*v.Participant), v.key()
	wide, narrow := repairAttempt(v)
	opened := v.RefusalReason == "" && pickupOperation(v.Cycle)
	if !opened && !wide && !narrow {
		return
	}
	if actions[agent] == nil {
		actions[agent] = map[statsCycleKey]holdActivity{}
	}
	old := actions[agent][key]
	actions[agent][key] = holdActivity{picked: old.picked || opened, worked: old.worked || wide, submitted: old.submitted || narrow}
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
		sum.RepairTried += count.RepairTried
		sum.PatchOrResumeTried += count.PatchOrResumeTried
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
