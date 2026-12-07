package model

import (
	"maps"
	"slices"
	"time"
)

// AssistCycle records an offer or intervention in one native hold generation.
// Actor is the first exec/resume operator; pickup actor/time live in audit.
// Several inspection commands can belong to the same cycle.
type AssistCycle struct {
	RunID, Step, Actor, NativeUID, NodeID, PodUID string
	Sequence, Generation                          int64
	StartedAt                                     time.Time
	FinishedAt                                    *time.Time
	Outcome, Cause                                string
	Exit                                          *int
	BeforeDigest, AfterDigest                     string
	Patch                                         AssistPatch
}

// AssistPatch retains metadata only. Patch bytes are never stored.
type AssistPatch struct {
	Digest, State string
	Size, Version int64
	Files         []string
}

// AssistHistory counts generations with exec/resume dispatch intent, including unknown dispatch.
// Cycles includes uncounted offers/pickups/reservations; LastSequence bounds paging independently of Count.
type AssistHistory struct {
	Count        int64
	LastSequence int64 `json:"-"`
	Steps        []string
	StepCounts   map[string]int64
	StepOutcomes map[string]string
	Cycles       []AssistCycle
	Patch        AssistPatch
}

func (v AssistHistory) Clone() AssistHistory {
	v.Steps = slices.Clone(v.Steps)
	v.StepCounts = maps.Clone(v.StepCounts)
	v.StepOutcomes = maps.Clone(v.StepOutcomes)
	v.Cycles = slices.Clone(v.Cycles)
	for i := range v.Cycles {
		v.Cycles[i].FinishedAt = copyPointer(v.Cycles[i].FinishedAt)
		v.Cycles[i].Exit = copyPointer(v.Cycles[i].Exit)
		v.Cycles[i].Patch.Files = slices.Clone(v.Cycles[i].Patch.Files)
	}
	v.Patch.Files = slices.Clone(v.Patch.Files)
	return v
}
