package fake

import (
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func applyAssistCycle(r *stateport.Run, actor string, q stateport.HoldAction, at time.Time) error {
	c := q.Cycle
	index := memoryHoldCycle(r, q)
	if c.Operation == "pickup" && index >= 0 && !stateport.NeedsAssistPickup(r.Assistance.Cycles[index]) {
		return noRunChange{}
	}
	if index >= 0 && c.RepeatsFix(r.Assistance.Cycles[index]) {
		return noRunChange{}
	}
	if c.Operation == "abandon" && index < 0 {
		return nil
	}
	switch c.Operation {
	case "observe":
		return observeMemoryAssistCycle(r, q, at, index)
	case "finish":
		if !closeMemoryNodeCycles(r, q, at) {
			return runProblem(publicerr.Conflict)
		}
		return nil
	default:
		closeMemoryNodeCycles(r, q, at)
		return joinMemoryAssistCycle(r, actor, q, at)
	}
}

func observeMemoryAssistCycle(r *stateport.Run, q stateport.HoldAction, at time.Time, index int) error {
	if q.Cycle.Cause == "dispatch_unknown" {
		return clearMemoryDispatch(r, q, index)
	}
	if !closeMemoryNodeCycles(r, q, at) {
		return noRunChange{}
	}
	return nil
}

func clearMemoryDispatch(r *stateport.Run, q stateport.HoldAction, index int) error {
	if index < 0 {
		return noRunChange{}
	}
	cycle := &r.Assistance.Cycles[index]
	if cycle.Step != q.Step || cycle.NativeUID != q.Cycle.NativeUID || cycle.Outcome != "open" || cycle.Cause != "dispatch_unknown" {
		return noRunChange{}
	}
	cycle.Cause = ""
	summarizeMemoryAssist(r)
	return nil
}

func joinMemoryAssistCycle(r *stateport.Run, actor string, q stateport.HoldAction, at time.Time) error {
	c := q.Cycle
	index, err := openMemoryAssistCycle(r, actor, q, at)
	if err != nil {
		return err
	}
	if err = updateAssistCycle(&r.Assistance.Cycles[index], *c, actor); err != nil {
		return err
	}
	if outcome := c.HoldOutcome(); outcome != "" {
		cycle := &r.Assistance.Cycles[index]
		cycle.Outcome, cycle.FinishedAt = outcome, new(at)
	}
	summarizeMemoryAssist(r)
	if r.Origin.AssistanceExclusion.Reason == "" {
		r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: q.Step}
	}
	r.Origin.Assisted = true
	if !stateport.RecordPatchInvalidation(r, c.PassedBeforePatch, c.PrePatchInFlight) {
		return runProblem(publicerr.InvalidInput)
	}
	return nil
}

func memoryHoldCycle(r *stateport.Run, q stateport.HoldAction) int {
	for i, cycle := range r.Assistance.Cycles {
		if cycle.NodeID == q.NodeID && cycle.PodUID == q.PodUID && cycle.Generation == q.Cycle.Generation {
			return i
		}
	}
	return -1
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
	if c.Generation <= generation || !c.OpensCycle() || c.FixSHA != "" {
		return 0, runProblem(publicerr.Conflict)
	}
	actor = c.Operator("", actor)
	seq := int64(len(h.Cycles) + 1)
	h.Cycles = append(h.Cycles, model.AssistCycle{RunID: r.ID, Sequence: seq, Step: q.Step, Actor: actor, NativeUID: c.NativeUID, NodeID: q.NodeID, PodUID: q.PodUID, Generation: c.Generation, StartedAt: at, Outcome: "open", Patch: model.AssistPatch{Version: seq, State: "none", Files: []string{}}})
	return len(h.Cycles) - 1, nil
}

func summarizeMemoryAssist(r *stateport.Run) {
	h := &r.Assistance
	h.Count, h.LastSequence, h.Steps = 0, 0, nil
	h.StepCounts = nil
	if len(h.Cycles) > 0 {
		h.StepCounts = map[string]int64{}
	}
	for _, cycle := range h.Cycles {
		if _, seen := h.StepCounts[cycle.Step]; !seen {
			h.Steps = append(h.Steps, cycle.Step)
			h.StepCounts[cycle.Step] = 0
		}
		if cycle.Actor != "" {
			h.Count++
			h.StepCounts[cycle.Step]++
		}
		h.LastSequence = max(h.LastSequence, cycle.Sequence)
	}
	h.Patch = model.CurrentAssistPatch(h.Cycles)
}

func updateAssistCycle(cycle *model.AssistCycle, c stateport.AssistCycleChange, actor string) error {
	cycle.Actor = c.Operator(cycle.Actor, actor)
	if err := stateport.CheckAssistCycleOpen(*cycle); err != nil {
		return err
	}
	if c.ReplacesFix(*cycle) {
		return runProblem(publicerr.Conflict)
	}
	if c.FixSHA != "" {
		cycle.FixSHA = c.FixSHA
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

func (m *runMemory) closeAssistCycles(r *stateport.Run, outcome string, at time.Time) error {
	for i := range r.Assistance.Cycles {
		c := &r.Assistance.Cycles[i]
		if c.Outcome != "open" {
			continue
		}
		if err := m.endRunHold(*r, *c, outcome, at); err != nil {
			return err
		}
		c.Outcome, c.FinishedAt, c.Cause, c.Exit = outcome, new(at), "", nil
	}
	return nil
}
