package stateport

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const AssistStatsRowCap = 1000

// AssistStatsFilter selects runs by start, or creation if never started.
// RunID narrows totals to one run. OnlyRun also narrows the history read.
type AssistStatsFilter struct {
	OnlyRun        bool
	RunID          string
	ExcludePlanted bool
	Repositories   []string
	Since, Until   time.Time
}

// AssistStatsRun contains durable cycles, offer receipts and native evidence.
type AssistStatsRun struct {
	HoldEnds []model.HoldEnd
	Run      Run
	Nodes    []Node
	Cycles   []model.AssistCycle
	Audits   []AssistStatsAudit
}

type AssistStatsAudit struct {
	HoldAudit
	At time.Time
}

type assistAccumulator struct {
	execs, holds, resumes            []float64
	topExec, topHold                 []model.AssistRunContribution
	maxResumes                       int
	counts                           model.AssistStatsCounts
	notOffered, unrecorded, refusals map[string]int
	waits, runMinutes                []float64
	abandonReasons                   map[string]int
	notPickedUp, fromSteps           map[string]int
	expiredReasons, outcomeCauses    map[string]int
	agents                           map[statsAgentKey]*model.AssistAgentCount
	passCauses                       map[statsCycleKey]string
}

func newAssistAccumulator() *assistAccumulator {
	return &assistAccumulator{outcomeCauses: map[string]int{}, agents: map[statsAgentKey]*model.AssistAgentCount{}, expiredReasons: map[string]int{}, fromSteps: map[string]int{}, notPickedUp: map[string]int{}, notOffered: map[string]int{}, unrecorded: map[string]int{}, refusals: map[string]int{}, abandonReasons: map[string]int{}}
}

type statsCycleKey struct {
	node, pod, native string
	generation        int64
}

func statsKey(c model.AssistCycle) statsCycleKey {
	return statsCycleKey{c.NodeID, c.PodUID, c.NativeUID, c.Generation}
}

func (a *assistAccumulator) cycleAudits(ctx context.Context, f AssistStatsRun) (map[statsCycleKey]AssistStatsAudit, error) {
	resumes := map[statsCycleKey]AssistStatsAudit{}
	for _, v := range f.Audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a.cycleAudit(v, resumes)
	}
	for _, v := range resumes {
		if v.FromStep != "" {
			a.fromSteps[v.FromStep]++
		}
	}
	a.counts.Resumes += len(resumes)
	a.counts.HoldsResumed += len(resumes)
	return resumes, nil
}

func (a *assistAccumulator) cycleAudit(v AssistStatsAudit, resumes map[statsCycleKey]AssistStatsAudit) {
	if v.RefusalReason != "" {
		if !v.FoldedRefusal {
			a.refusals[v.RefusalReason]++
			a.counts.RefusalCount++
		}
		return
	}
	if v.Cycle == nil {
		return
	}
	if v.Cycle.Operation == "exec" {
		a.counts.ExecSessions++
	}
	selectStatsResume(resumes, v)
}

func selectStatsResume(resumes map[statsCycleKey]AssistStatsAudit, v AssistStatsAudit) {
	if v.Cycle == nil || v.Cycle.Operation != "resume" || v.RefusalReason != "" {
		return
	}
	key := v.key()
	if old, ok := resumes[key]; !ok || v.At.Before(old.At) || v.At.Equal(old.At) && v.ID < old.ID {
		resumes[key] = v
	}
}

type statsCycleEvidence struct {
	original *AssistStatsRun
	receipts holdEndReceipts
}

func (a *assistAccumulator) cycles(ctx context.Context, f AssistStatsRun, holds []model.AssistCycle, evidence statsCycleEvidence) (map[statsCycleKey]AssistStatsAudit, error) {
	a.holdClaims(f)
	resumes, err := a.cycleAudits(ctx, f)
	if err != nil {
		return nil, err
	}
	if err := a.agentHolds(ctx, f, resumes); err != nil {
		return nil, err
	}
	if err := a.offers(ctx, f, holds, evidence.receipts); err != nil {
		return nil, err
	}
	resumed := len(resumes) > 0 || f.Run.Origin.Resumed()
	if f.Run.Origin.Resumed() {
		a.counts.Resumes++
		if terminalResumeRan(f.Run) {
			a.counts.StepsContinued++
			if f.Run.Status == stepmodel.RunPassed {
				a.counts.SuccessfulContinuations++
			}
		}
	}
	if err := a.resumedCycles(ctx, f, resumes, evidence); err != nil {
		return nil, err
	}
	if resumed {
		a.resumedRun(f.Run.Status)
	}
	return resumes, nil
}

func (a *assistAccumulator) resumedCycles(ctx context.Context, f AssistStatsRun, resumes map[statsCycleKey]AssistStatsAudit, evidence statsCycleEvidence) error {
	for _, c := range f.Cycles {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.Patch.State == "sealed" {
			a.counts.PatchesCaptured++
		}
	}
	history, cycles, err := statsResumeHistory(ctx, f, resumes, evidence.original)
	if err != nil {
		return err
	}
	var elapsed *float64
	priorPatch := ""
	for _, v := range history {
		if err := ctx.Err(); err != nil {
			return err
		}
		key := v.key()
		c, ok := cycles[key]
		if _, included := resumes[key]; included {
			if !ok {
				a.counts.HoldToResumeUnknown++
				continue
			}
			held := f.holdStartedAt(c)
			a.resumedCycle(held, v.At)
			outcome := evidence.receipts.outcome(c)
			if outcome == stepmodel.HoldResumedPassed {
				elapsed = longestPassHold(elapsed, f.Run.StartedAt, held, c.StartedAt)
				a.recordPassPatch(c, v, priorPatch)
			}
			a.observedResume(f.Run.Status, c, outcome, v)
		}
		if c.Patch.Digest != "" {
			priorPatch = c.Patch.Digest
		}
	}
	a.recordRunElapsed(elapsed)
	return nil
}

// Patch lineage includes every accepted resume. Exclusion limits credit, while
// a patch from an excluded hold can still be present on the same run.
func statsResumeHistory(ctx context.Context, facts AssistStatsRun, resumes map[statsCycleKey]AssistStatsAudit, original *AssistStatsRun) ([]AssistStatsAudit, map[statsCycleKey]model.AssistCycle, error) {
	if original != nil {
		facts = *original
		resumes = maps.Clone(resumes)
		for _, v := range facts.Audits {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			selectStatsResume(resumes, v)
		}
	}
	cycles := make(map[statsCycleKey]model.AssistCycle, len(facts.Cycles))
	for _, c := range facts.Cycles {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		cycles[statsKey(c)] = c
	}
	return orderedResumes(resumes), cycles, nil
}

func longestPassHold(elapsed *float64, start *time.Time, held, pickup time.Time) *float64 {
	if !validSavedTimes(start, held, pickup) {
		return elapsed
	}
	minutes := held.Sub(*start).Minutes()
	if elapsed == nil || minutes > *elapsed {
		return &minutes
	}
	return elapsed
}

func (a *assistAccumulator) recordPassPatch(c model.AssistCycle, v AssistStatsAudit, previous string) {
	if a.passCauses == nil {
		a.passCauses = map[statsCycleKey]string{}
	}
	switch {
	case c.Patch.Digest != "" && c.Patch.Digest != previous:
		a.counts.PassesWithNewPatch++
		a.passCauses[statsKey(c)] = "fixed by patch"
	case c.Patch.Digest != "" || previous != "":
		a.counts.PassesWithUnchangedPatch++
	default:
		a.counts.PassesWithoutPatch++
	}
	if v.Flake && a.passCauses[statsKey(c)] == "" {
		a.passCauses[statsKey(c)] = "flake resumed"
	}
}

func orderedResumes(resumes map[statsCycleKey]AssistStatsAudit) []AssistStatsAudit {
	out := slices.Collect(maps.Values(resumes))
	slices.SortFunc(out, func(a, b AssistStatsAudit) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.ID, b.ID),
			cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.PodUID, b.PodUID),
			cmp.Compare(a.Cycle.NativeUID, b.Cycle.NativeUID), cmp.Compare(a.Cycle.Generation, b.Cycle.Generation))
	})
	return out
}

func (v AssistStatsAudit) key() statsCycleKey {
	return statsCycleKey{v.NodeID, v.PodUID, v.Cycle.NativeUID, v.Cycle.Generation}
}

func (a *assistAccumulator) observedResume(status stepmodel.RunStatus, c model.AssistCycle, outcome string, v AssistStatsAudit) {
	if outcome == stepmodel.HoldResumedPassed {
		a.counts.HoldsPassed++
		if count := a.auditAgent(v); count != nil {
			count.Passed++
		}
	}
	if outcome == stepmodel.HoldResumedFailed {
		a.counts.HoldsFailed++
	}
	if observedContinuation(status, c, outcome) {
		a.counts.StepsContinued++
		if outcome != stepmodel.HoldResumedFailed {
			a.counts.SuccessfulContinuations++
		}
	}
}

func (a *assistAccumulator) recordRunElapsed(elapsed *float64) {
	if elapsed != nil {
		a.counts.MinutesNotRepeated = elapsed
		a.counts.MinutesNotRepeatedSamples++
	} else if a.counts.HoldsPassed > 0 {
		a.counts.MinutesNotRepeatedUnknown++
	}
}

// A controller node can start even when its authored container never does.
// Timing receipts retain container starts separately; carried receipts predate
// this successor and cannot prove that a resumed step executed.
func terminalResumeRan(r Run) bool {
	for _, step := range r.Steps {
		timing := step.Timing
		if timing == nil || timing.WorkflowUID == "" || timing.WorkflowUID != r.Origin.NativeUID() {
			continue
		}
		for _, attempt := range timing.Attempts {
			if attempt.Inconsistent {
				continue
			}
			for _, container := range attempt.Containers {
				if !container.Inconsistent && container.Started != nil && !container.Started.IsZero() && !container.Started.Before(r.CreatedAt) {
					return true
				}
			}
		}
	}
	return false
}

func observedContinuation(status stepmodel.RunStatus, c model.AssistCycle, outcome string) bool {
	switch outcome {
	case stepmodel.HoldResumedPassed, stepmodel.HoldResumedFailed:
		return true
	case "", stepmodel.HoldResumed:
		switch c.Outcome {
		case "", "open", "unknown", "lost", stepmodel.HoldResumed:
			return status == stepmodel.RunPassed && c.Cause != "generation_advanced"
		}
	}
	return false
}

func (a *assistAccumulator) resumedCycle(held, resumed time.Time) {
	if !held.IsZero() && !resumed.Before(held) {
		a.waits = append(a.waits, resumed.Sub(held).Seconds())
	} else {
		a.counts.HoldToResumeUnknown++
	}
}

func (a *assistAccumulator) resumedRun(status stepmodel.RunStatus) {
	switch status {
	case stepmodel.RunPassed:
		a.counts.ResumedPassedRuns++
	case stepmodel.RunFailed:
		a.counts.ResumedFailedRuns++
	default:
		a.counts.ResumedUnknownRuns++
	}
}

func (a *assistAccumulator) result() model.AssistStatsCounts {
	c := a.counts
	a.activityResult(&c)
	c.NotOfferedReasons, c.Refusals = reasonCounts(a.notOffered), reasonCounts(a.refusals)
	c.UnrecordedHoldReasons = reasonCounts(a.unrecorded)
	c.ReleaseReasons = reasonCounts(a.abandonReasons)
	c.NotOpenedReasons = reasonCounts(a.notPickedUp)
	c.ExpiredHoldReasons = reasonCounts(a.expiredReasons)
	c.OutcomeCauses = reasonCounts(a.outcomeCauses)
	if len(a.fromSteps) > 0 {
		c.ResumesByFromStep = maps.Clone(a.fromSteps)
	}
	c.HoldToResumeSamples = len(a.waits)
	c.HoldToResumeSeconds = statsMedian(a.waits)
	c.MedianRunMinutes = statsMedian(a.runMinutes)
	c.Agents = a.agentResult()
	return c
}

func reasonCounts(m map[string]int) []model.AssistReasonCount {
	counts := map[string]int{}
	for reason, count := range m {
		switch reason {
		case "shared mirror":
			reason = "shared storage"
		case "not armed: shared mirror":
			reason = "not armed: shared storage"
		}
		counts[reason] += count
	}
	out := []model.AssistReasonCount{}
	for reason, count := range counts {
		out = append(out, model.AssistReasonCount{Reason: reason, Count: count})
	}
	slices.SortFunc(out, func(a, b model.AssistReasonCount) int { return cmp.Compare(a.Reason, b.Reason) })
	return out
}

func statsMedian(v []float64) *float64 {
	if len(v) == 0 {
		return nil
	}
	slices.Sort(v)
	m := v[len(v)/2]
	if len(v)%2 == 0 {
		m = (m + v[len(v)/2-1]) / 2
	}
	return &m
}

// AssistStatsCoverage describes only loaded cohort evidence, never a global
// refusal-history boundary. Facts must be complete and in the reader's start/sequence order.
func AssistStatsCoverage(facts []AssistStatsRun) (covered, refusals *time.Time) {
	for _, f := range facts {
		at := f.Run.CreatedAt
		if f.Run.StartedAt != nil {
			at = *f.Run.StartedAt
		}
		covered = new(at)
		for _, a := range f.Audits {
			if a.RefusalReason != "" && (refusals == nil || a.At.Before(*refusals)) {
				refusals = new(a.At)
			}
		}
	}
	return covered, refusals
}
