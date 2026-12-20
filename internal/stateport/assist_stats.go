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
// RunID, when set, narrows that cohort to the one run.
type AssistStatsFilter struct {
	Repositories []string
	Since, Until time.Time
	RunID        string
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
	expiredReasons                   map[string]int
	agents                           map[statsAgentKey]*model.AssistAgentCount
}

func newAssistAccumulator() *assistAccumulator {
	return &assistAccumulator{agents: map[statsAgentKey]*model.AssistAgentCount{}, expiredReasons: map[string]int{}, fromSteps: map[string]int{}, notPickedUp: map[string]int{}, notOffered: map[string]int{}, unrecorded: map[string]int{}, refusals: map[string]int{}, abandonReasons: map[string]int{}}
}

type statsCycleKey struct {
	node, pod, native string
	generation        int64
}

func statsKey(c model.AssistCycle) statsCycleKey {
	return statsCycleKey{c.NodeID, c.PodUID, c.NativeUID, c.Generation}
}

func statsAuditKey(a AssistStatsAudit) statsCycleKey {
	return statsCycleKey{a.NodeID, a.PodUID, a.Cycle.NativeUID, a.Cycle.Generation}
}

func (a *assistAccumulator) cycleAudits(ctx context.Context, f AssistStatsRun, receipts holdEndReceipts) (map[statsCycleKey]AssistStatsAudit, error) {
	resumes := map[statsCycleKey]AssistStatsAudit{}
	intents := map[statsCycleKey]AssistStatsAudit{}
	for _, v := range f.Audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a.cycleAudit(v, resumes, intents)
	}
	a.countReleasedHolds(receipts, intents)
	for _, v := range resumes {
		if v.FromStep != "" {
			a.fromSteps[v.FromStep]++
		}
	}
	a.counts.Resumes += len(resumes)
	a.counts.HoldsResumed += len(resumes)
	return resumes, nil
}

func (a *assistAccumulator) cycleAudit(v AssistStatsAudit, resumes, released map[statsCycleKey]AssistStatsAudit) {
	if v.RefusalReason != "" {
		a.refusals[v.RefusalReason]++
		return
	}
	if v.Cycle == nil {
		return
	}
	key := statsAuditKey(v)
	switch v.Cycle.Operation {
	case "exec":
		a.counts.ExecSessions++
	case "abandon":
		// The first audit owns the reason even when a release intent is repeated.
		if old, ok := released[key]; v.Category != "" && (!ok || v.ID < old.ID) {
			released[key] = v
		}
	case "resume":
		if old, ok := resumes[key]; !ok || v.At.Before(old.At) {
			resumes[key] = v
		}
	}
}

func (a *assistAccumulator) countReleasedHolds(receipts holdEndReceipts, intents map[statsCycleKey]AssistStatsAudit) {
	released := map[statsCycleKey]model.HoldEnd{}
	for key := range receipts.acknowledgements {
		if end := receipts.ends[key]; HoldEnding("", end.Outcome, true) == stepmodel.HoldReleased {
			released[key] = end
		}
	}
	for key, end := range receipts.ends {
		if HoldEnding("", end.Outcome, false) == stepmodel.HoldReleased {
			released[key] = end
		}
	}
	a.counts.ReleasedHolds += len(released)
	for key, end := range released {
		category, reason := end.Category, end.Reason
		if first, ok := intents[key]; ok {
			category, reason = first.Category, first.Reason
		}
		if category == "" {
			category = "unknown"
		}
		if category == "other" && reason != "" {
			category += ": " + reason
		}
		a.abandonReasons[category]++
	}
}

func (a *assistAccumulator) cycles(ctx context.Context, f AssistStatsRun, holds []model.AssistCycle) error {
	a.holdClaims(f)
	receipts := f.holdEndReceipts()
	resumes, err := a.cycleAudits(ctx, f, receipts)
	if err != nil {
		return err
	}
	if err = a.agentHolds(ctx, f, resumes); err != nil {
		return err
	}
	if err := a.offers(ctx, f, holds, receipts); err != nil {
		return err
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
	failedAgain, err := a.resumedCycles(ctx, f, resumes, receipts)
	if err != nil {
		return err
	}
	a.counts.HoldToResumeUnknown += len(resumes)
	if resumed {
		a.resumedRun(f.Run.Status, failedAgain)
	}
	return nil
}

func (a *assistAccumulator) resumedCycles(ctx context.Context, f AssistStatsRun, resumes map[statsCycleKey]AssistStatsAudit, receipts holdEndReceipts) (bool, error) {
	failedAgain := false
	for _, c := range f.Cycles {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if c.Patch.State == "sealed" {
			a.counts.PatchesCaptured++
		}
		v, ok := resumes[statsKey(c)]
		if !ok {
			continue
		}
		delete(resumes, statsKey(c))
		switch receipts.outcome(c) {
		case stepmodel.HoldResumedFailed:
			failedAgain = true
			a.counts.HoldsFailed++
		case stepmodel.HoldResumedPassed:
			a.counts.HoldsPassed++
			a.savedMinutes(f, c)
			if count := a.auditAgent(v); count != nil {
				count.Passed++
			}
		}
		if observedContinuation(f.Run.Status, c) {
			a.counts.StepsContinued++
			if c.Outcome != "failed" {
				a.counts.SuccessfulContinuations++
			}
		}
		a.resumedCycle(c, v)
	}
	return failedAgain, nil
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

func observedContinuation(status stepmodel.RunStatus, c model.AssistCycle) bool {
	switch c.Outcome {
	case "passed", "failed":
		return true
	case "", "open", "unknown", "lost":
		return status == stepmodel.RunPassed && c.Cause != "generation_advanced"
	default:
		return false
	}
}

func (a *assistAccumulator) resumedCycle(c model.AssistCycle, v AssistStatsAudit) {
	if !c.StartedAt.IsZero() && !v.At.Before(c.StartedAt) {
		a.waits = append(a.waits, v.At.Sub(c.StartedAt).Seconds())
	} else {
		a.counts.HoldToResumeUnknown++
	}
}

func (a *assistAccumulator) resumedRun(status stepmodel.RunStatus, failedAgain bool) {
	if status == stepmodel.RunPassed {
		a.counts.ResumedPassedRuns++
	}
	if failedAgain || status == stepmodel.RunFailed {
		a.counts.ResumedFailedRuns++
	}
	if status != stepmodel.RunPassed && status != stepmodel.RunFailed {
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
