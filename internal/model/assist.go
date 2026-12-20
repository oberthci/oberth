package model

import (
	"maps"
	"slices"
	"time"
)

// AssistCycle attributes assistance in one native hold generation.
// Actor is the first pickup, exec or resume operator.
// Several inspection commands can belong to the same cycle.
type AssistCycle struct {
	RunID, Step, Actor, NativeUID, NodeID, PodUID string
	Sequence, Generation                          int64
	StartedAt                                     time.Time
	FinishedAt                                    *time.Time
	Outcome, Cause                                string
	Exit                                          *int
	BeforeDigest, AfterDigest                     string
	FixSHA                                        string `json:",omitempty"`
	Patch                                         AssistPatch
}

// AssistPatch retains metadata only. Patch bytes are never stored.
type AssistPatch struct {
	Digest, State string
	Size, Version int64
	Files         []string
}

// AssistHistory counts generations with a pickup or exec/resume dispatch intent.
// Cycles includes uncounted reservations; LastSequence bounds paging independently of Count.
// StepCycles includes reservations. LatestCycles only includes attributed cycles.
// Both are independent of the page cursor.
type AssistHistory struct {
	Count        int64
	LastSequence int64 `json:"-"`
	Steps        []string
	StepCounts   map[string]int64
	StepOutcomes map[string]string
	LatestCycles map[string]AssistCycle `json:"-"`
	StepCycles   map[string]AssistCycle `json:"-"`
	Cycles       []AssistCycle
	Patch        AssistPatch
}

func (v AssistHistory) Clone() AssistHistory {
	v.Steps = slices.Clone(v.Steps)
	v.StepCounts = maps.Clone(v.StepCounts)
	v.StepOutcomes = maps.Clone(v.StepOutcomes)
	v.LatestCycles = maps.Clone(v.LatestCycles)
	v.StepCycles = maps.Clone(v.StepCycles)
	v.Cycles = slices.Clone(v.Cycles)
	for i := range v.Cycles {
		v.Cycles[i].FinishedAt = copyPointer(v.Cycles[i].FinishedAt)
		v.Cycles[i].Exit = copyPointer(v.Cycles[i].Exit)
		v.Cycles[i].Patch.Files = slices.Clone(v.Cycles[i].Patch.Files)
	}
	v.Patch.Files = slices.Clone(v.Patch.Files)
	return v
}
