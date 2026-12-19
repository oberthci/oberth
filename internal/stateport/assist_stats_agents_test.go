package stateport

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Two holds of one run, resumed by two agents that share one identity.
func TestAssistStatsCountsEachResumedHoldAndAgent(t *testing.T) {
	start := time.Date(2026, 12, 19, 1, 42, 0, 0, time.UTC)
	r := Run{RunSummary: stepmodel.RunSummary{ID: "two-holds", Repo: "origin/team/repo", Status: stepmodel.RunPassed, StartedAt: &start}, Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}}
	f := AssistStatsRun{Run: r}
	for _, hold := range []struct {
		node, agent string
		held        time.Duration
	}{{"shard-0", "repair-a", 10 * time.Minute}, {"shard-7", "repair-b", 28 * time.Minute}} {
		pod := hold.node + "-pod"
		cycle := func(op string) *AssistCycleChange {
			return &AssistCycleChange{Operation: op, NativeUID: "native", Generation: 1}
		}
		at := start.Add(hold.held)
		labelled := &model.HoldParticipant{Actor: "coordinator", Label: hold.agent, At: at}
		f.Cycles = append(f.Cycles, model.AssistCycle{Step: hold.node, NodeID: hold.node, PodUID: pod, NativeUID: "native", Generation: 1, StartedAt: at.Add(time.Minute), Outcome: "passed"})
		f.Audits = append(f.Audits,
			AssistStatsAudit{At: at, HoldAudit: HoldAudit{Kind: "offer", NodeID: hold.node, PodUID: pod, HeldSince: at, Cycle: cycle("offer")}},
			AssistStatsAudit{At: at.Add(time.Minute), HoldAudit: HoldAudit{Kind: "cycle", NodeID: hold.node, PodUID: pod, Participant: labelled, Cycle: cycle("claim")}},
			AssistStatsAudit{At: at.Add(2 * time.Minute), HoldAudit: HoldAudit{Kind: "cycle", NodeID: hold.node, PodUID: pod, Participant: labelled, Cycle: cycle("resume")}},
		)
	}
	// A caller without a label stays under its identity; another identity
	// that borrows a label or an identity name keeps its own rows.
	for _, p := range []*model.HoldParticipant{{Actor: "coordinator", At: start}, {Actor: "other", Label: "repair-a", At: start}, {Actor: "other", Label: "coordinator", At: start}} {
		f.Audits = append(f.Audits, AssistStatsAudit{At: start.Add(11 * time.Minute), HoldAudit: HoldAudit{Kind: "cycle", NodeID: "shard-0", PodUID: "shard-0-pod", Participant: p, Cycle: &AssistCycleChange{Operation: "exec", NativeUID: "native", Generation: 1}}})
	}
	c, _ := aggregateStats(t, []AssistStatsRun{f})
	if c.HoldsResumed != 2 || c.HoldsPassed != 2 || c.MinutesNotRepeatedSamples != 1 || c.MinutesNotRepeated == nil || *c.MinutesNotRepeated != 28 {
		t.Fatalf("resumed %d passed %d minutes %v over %d samples; want 2 holds and 28 minutes over 1 run", c.HoldsResumed, c.HoldsPassed, c.MinutesNotRepeated, c.MinutesNotRepeatedSamples)
	}
	if c.ResumedPassedRuns != 1 {
		t.Fatal("whole runs are still counted once", c.ResumedPassedRuns)
	}
	want := []model.AssistAgentCount{{Agent: "coordinator", Actor: "coordinator", Opened: 1, RepairTried: 1}, {Agent: "coordinator", Actor: "other", Opened: 1, RepairTried: 1}, {Agent: "repair-a", Actor: "coordinator", Opened: 1, RepairTried: 1, PatchOrResumeTried: 1, Resumed: 1, Passed: 1}, {Agent: "repair-a", Actor: "other", Opened: 1, RepairTried: 1}, {Agent: "repair-b", Actor: "coordinator", Opened: 1, RepairTried: 1, PatchOrResumeTried: 1, Resumed: 1, Passed: 1}}
	if !reflect.DeepEqual(c.Agents, want) {
		t.Fatalf("agents %+v; want %+v", c.Agents, want)
	}
}
