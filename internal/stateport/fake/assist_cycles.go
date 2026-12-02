package fake

import (
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func applyAssistCycle(r *stateport.Run, actor string, q stateport.HoldAction, at time.Time) error {
	c := q.Cycle
	if r.Origin.NativeUID() != c.NativeUID || runTerminal(*r) {
		return runProblem(publicerr.Conflict)
	}
	if memoryHoldReadRecorded(r, q) {
		return noRunChange{}
	}
	closed := closeMemoryNodeCycles(r, q, at)
	if c.Operation == "observe" {
		if !closed {
			return noRunChange{}
		}
		return nil
	}
	if c.Operation == "finish" {
		if !closed {
			return runProblem(publicerr.Conflict)
		}
		return nil
	}
	index, err := openMemoryAssistCycle(r, actor, q, at)
	if err != nil {
		return err
	}
	if err = updateAssistCycle(&r.Assistance.Cycles[index], *c); err != nil {
		return err
	}
	if outcome := c.HoldOutcome(); outcome != "" {
		cycle := &r.Assistance.Cycles[index]
		cycle.Outcome, cycle.FinishedAt = outcome, new(at)
	}
	summarizeMemoryAssist(r)
	r.Origin.Assisted = true
	return nil
}

func memoryHoldReadRecorded(r *stateport.Run, q stateport.HoldAction) bool {
	c := q.Cycle
	if c.Operation != "pickup" && c.Operation != "expire" {
		return false
	}
	for _, cycle := range r.Assistance.Cycles {
		if cycle.NodeID == q.NodeID && cycle.PodUID == q.PodUID && cycle.Generation == c.Generation {
			return c.Operation == "pickup" || cycle.Outcome == "expired"
		}
	}
	return false
}

func closeMemoryNodeCycles(r *stateport.Run, q stateport.HoldAction, at time.Time) bool {
	closed := false
	for i := range r.Assistance.Cycles {
		cycle := &r.Assistance.Cycles[i]
		if cycle.NodeID != q.NodeID || cycle.Outcome != "open" {
			continue
		}
		exact := cycle.Generation == q.Cycle.Generation && cycle.PodUID == q.PodUID
		if cycle.Generation < q.Cycle.Generation || q.Cycle.Operation == "finish" && exact {
			cycle.Outcome, cycle.Cause, cycle.FinishedAt, cycle.Exit = "unknown", "generation_advanced", new(at), nil
			if q.Cycle.Operation == "finish" && exact {
				cycle.Outcome, cycle.Cause, cycle.Exit = q.Cycle.Outcome, q.Cycle.Cause, q.Cycle.Exit
			}
			closed = true
		}
	}
	return closed
}

func openMemoryAssistCycle(r *stateport.Run, actor string, q stateport.HoldAction, at time.Time) (int, error) {
	h, c := &r.Assistance, q.Cycle
	var generation int64
	for i, cycle := range h.Cycles {
		if cycle.NodeID != q.NodeID {
			continue
		}
		if cycle.PodUID == q.PodUID {
			generation = max(generation, cycle.Generation)
			if cycle.Generation == c.Generation {
				return i, nil
			}
		}
		if cycle.Outcome == "open" {
			return 0, runProblem(publicerr.Conflict)
		}
	}
	if c.Generation <= generation || !c.OpensCycle() {
		return 0, runProblem(publicerr.Conflict)
	}
	seq := int64(len(h.Cycles) + 1)
	h.Cycles = append(h.Cycles, model.AssistCycle{RunID: r.ID, Sequence: seq, Step: q.Step, Actor: actor, NativeUID: c.NativeUID, NodeID: q.NodeID, PodUID: q.PodUID, Generation: c.Generation, StartedAt: at, Outcome: "open", Patch: model.AssistPatch{Version: seq, State: "none", Files: []string{}}})
	return len(h.Cycles) - 1, nil
}

func summarizeMemoryAssist(r *stateport.Run) {
	h := &r.Assistance
	h.Count, h.Steps = int64(len(h.Cycles)), nil
	h.StepCounts = nil
	if h.Count > 0 {
		h.StepCounts = map[string]int64{}
	}
	for _, cycle := range h.Cycles {
		if h.StepCounts[cycle.Step] == 0 {
			h.Steps = append(h.Steps, cycle.Step)
		}
		h.StepCounts[cycle.Step]++
	}
	h.Patch = model.CurrentAssistPatch(h.Cycles)
}

func updateAssistCycle(cycle *model.AssistCycle, c stateport.AssistCycleChange) error {
	if cycle.Outcome != "open" {
		return runProblem(publicerr.Conflict)
	}
	if c.BeforeDigest != "" && cycle.BeforeDigest != "" && c.BeforeDigest != cycle.BeforeDigest {
		return runProblem(publicerr.Conflict)
	}
	if c.BeforeDigest != "" {
		cycle.BeforeDigest = c.BeforeDigest
	}
	if c.AfterDigest != "" {
		cycle.AfterDigest = c.AfterDigest
	}
	if c.Cause != "" || c.Exit != nil {
		cycle.Cause, cycle.Exit = c.Cause, c.Exit
	}
	if c.Patch != nil {
		cycle.Patch = *c.Patch
		cycle.Patch.Version = cycle.Sequence
	}
	return nil
}

func closeMemoryAssistCycles(r *stateport.Run, outcome string, at time.Time) {
	for i := range r.Assistance.Cycles {
		c := &r.Assistance.Cycles[i]
		if c.Outcome == "open" {
			c.Outcome, c.FinishedAt, c.Cause, c.Exit = outcome, new(at), "", nil
		}
	}
}
