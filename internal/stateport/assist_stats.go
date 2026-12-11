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

type AssistStatsFilter struct {
	Repositories []string
	Since, Until time.Time
}

// AssistStatsRun contains durable cycles, offer receipts and native evidence.
type AssistStatsRun struct {
	Run    Run
	Nodes  []Node
	Cycles []model.AssistCycle
	Audits []AssistStatsAudit
}

type AssistStatsAudit struct {
	HoldAudit
	At time.Time
}

type assistAccumulator struct {
	execs, holds, resumes                                        []float64
	topExec, topHold                                             []model.AssistRunContribution
	maxResumes                                                   int
	counts                                                       model.AssistStatsCounts
	notOffered, unrecorded, refusals, savedUnknown, savedMethods map[string]int
	waits, saved                                                 []float64
	abandonReasons                                               map[string]int
	notPickedUp, fromSteps                                       map[string]int
}

func newAssistAccumulator() *assistAccumulator {
	return &assistAccumulator{fromSteps: map[string]int{}, notPickedUp: map[string]int{}, notOffered: map[string]int{}, unrecorded: map[string]int{}, refusals: map[string]int{}, savedUnknown: map[string]int{}, savedMethods: map[string]int{}, abandonReasons: map[string]int{}}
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
	released := map[statsCycleKey]AssistStatsAudit{}
	for _, v := range f.Audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a.cycleAudit(v, resumes, released)
	}
	if err := a.abandonedHolds(ctx, f.Cycles, released); err != nil {
		return nil, err
	}
	for _, v := range resumes {
		if v.FromStep != "" {
			a.fromSteps[v.FromStep]++
		}
	}
	a.counts.Resumes += len(resumes)
	return resumes, nil
}

func (a *assistAccumulator) cycleAudit(v AssistStatsAudit, resumes, released map[statsCycleKey]AssistStatsAudit) {
	if v.RefusalReason != "" {
		a.refusals[v.RefusalReason]++
	}
	if v.Cycle == nil {
		return
	}
	key := statsCycleKey{v.NodeID, v.PodUID, v.Cycle.NativeUID, v.Cycle.Generation}
	switch v.Cycle.Operation {
	case "exec":
		a.counts.ExecSessions++
	case "abandon":
		// The first audit owns the reason even when a release intent is repeated.
		if old, ok := released[key]; !ok || v.ID < old.ID {
			released[key] = v
		}
	case "resume":
		if old, ok := resumes[key]; !ok || v.At.Before(old.At) {
			resumes[key] = v
		}
	}
}

func (a *assistAccumulator) abandonedHolds(ctx context.Context, cycles []model.AssistCycle, released map[statsCycleKey]AssistStatsAudit) error {
	for _, c := range cycles {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.Outcome == "abandoned" {
			if key := statsKey(c); released[key].Cycle == nil {
				released[key] = AssistStatsAudit{}
			}
		}
	}
	a.counts.ReleasedHolds += len(released)
	for _, v := range released {
		category := v.Category
		if category == "" {
			category = "unknown"
		}
		a.abandonReasons[category]++
	}
	return nil
}

func (a *assistAccumulator) cycles(ctx context.Context, f AssistStatsRun, holds []model.AssistCycle) error {
	resumes, err := a.cycleAudits(ctx, f)
	if err != nil {
		return err
	}
	if err := a.offers(ctx, f, holds); err != nil {
		return err
	}
	nodes := map[string]Node{}
	for _, n := range f.Nodes {
		if err := ctx.Err(); err != nil {
			return err
		}
		nodes[n.NodeID] = n
	}
	resumed := len(resumes) > 0
	failedAgain, err := a.resumedCycles(ctx, f, resumes, nodes)
	if err != nil {
		return err
	}
	a.counts.HoldToResumeUnknown += len(resumes)
	if f.Run.Status == stepmodel.RunPassed {
		for range resumes {
			if err := ctx.Err(); err != nil {
				return err
			}
			a.unknownSaved("hold cycle identity unmatched")
		}
	}
	if resumed {
		a.resumedRun(f.Run.Status, failedAgain)
	}
	return nil
}

func (a *assistAccumulator) resumedCycles(ctx context.Context, f AssistStatsRun, resumes map[statsCycleKey]AssistStatsAudit, nodes map[string]Node) (bool, error) {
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
		failedAgain = failedAgain || c.Outcome == "failed"
		a.resumedCycle(f, c, v, nodes[c.NodeID])
	}
	return failedAgain, nil
}

func (a *assistAccumulator) resumedCycle(f AssistStatsRun, c model.AssistCycle, v AssistStatsAudit, n Node) {
	if !c.StartedAt.IsZero() && !v.At.Before(c.StartedAt) {
		a.waits = append(a.waits, v.At.Sub(c.StartedAt).Seconds())
	} else {
		a.counts.HoldToResumeUnknown++
	}
	if f.Run.Status != stepmodel.RunPassed {
		return
	}
	switch c.Outcome {
	case "passed", "failed":
		a.addSaved(f, c, n, "helper outcome")
	case "", "open", "unknown", "lost":
		if c.Cause != "generation_advanced" {
			a.addSaved(f, c, n, "run verdict")
			return
		}
		a.unknownSaved("hold generation advanced")
	default:
		reason := "hold outcome " + c.Outcome
		if c.Cause == "generation_advanced" {
			reason = "hold generation advanced"
		}
		a.unknownSaved(reason)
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

func (a *assistAccumulator) addSaved(f AssistStatsRun, c model.AssistCycle, n Node, method string) {
	for _, old := range n.History {
		if heldAttemptMatches(c, old) {
			n = old
			break
		}
	}
	if reason := savedUnknownReason(f.Run, c, n); reason != "" {
		a.unknownSaved(reason)
		return
	}
	a.saved = append(a.saved, n.StartedAt.Sub(*f.Run.StartedAt).Seconds())
	a.savedMethods[method]++
}

func (a *assistAccumulator) unknownSaved(reason string) {
	a.counts.TimeSavedUnknown++
	a.savedUnknown[reason]++
}

func heldAttemptMatches(c model.AssistCycle, n Node) bool {
	return n.NodeID == c.NodeID && n.Path == c.Step && n.PodUID == c.PodUID
}

func savedUnknownReason(r Run, c model.AssistCycle, n Node) string {
	switch {
	case r.StartedAt == nil:
		return "run start missing"
	case n.NodeID == "":
		return "held attempt missing"
	case !heldAttemptMatches(c, n):
		return "held attempt identity changed"
	case n.PodReplaced:
		return "held Pod replaced"
	case n.StartedAt == nil:
		return "held attempt start missing"
	case n.StartedAt.Before(*r.StartedAt):
		return "held attempt started before run"
	case n.StartedAt.After(c.StartedAt):
		return "held attempt started after hold"
	}
	return ""
}

func (a *assistAccumulator) result() model.AssistStatsCounts {
	c := a.counts
	a.activityResult(&c)
	c.NotOfferedReasons, c.Refusals = reasonCounts(a.notOffered), reasonCounts(a.refusals)
	c.UnrecordedHoldReasons = reasonCounts(a.unrecorded)
	c.TimeSavedUnknownReasons = reasonCounts(a.savedUnknown)
	c.AbandonReasons = reasonCounts(a.abandonReasons)
	c.NotPickedUpReasons = reasonCounts(a.notPickedUp)
	if len(a.fromSteps) > 0 {
		c.ResumesByFromStep = maps.Clone(a.fromSteps)
	}
	if len(a.savedMethods) > 0 {
		c.TimeSavedMethods = reasonCounts(a.savedMethods)
	}
	c.HoldToResumeSamples, c.TimeSavedResumes = len(a.waits), len(a.saved)
	c.HoldToResumeSeconds, c.MedianTimeSavedSeconds = statsMedian(a.waits), statsMedian(a.saved)
	if len(a.saved) > 0 {
		sum := 0.0
		for _, v := range a.saved {
			sum += v
		}
		c.TimeSavedSeconds = &sum
	}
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
