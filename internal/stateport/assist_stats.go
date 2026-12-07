package stateport

import (
	"cmp"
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
	counts                                                       model.AssistStatsCounts
	notOffered, unrecorded, refusals, savedUnknown, savedMethods map[string]int
	waits, saved                                                 []float64
	abandonReasons                                               map[string]int
}

// AssistStatsAccumulator accepts fully loaded pages without retaining run evidence.
// Exact medians retain only duration samples; callers bound their input workload.
type AssistStatsAccumulator struct {
	total *assistAccumulator
	repos map[string]*assistAccumulator
}

// Add includes a complete page in totals and repository breakdowns.
func (a *AssistStatsAccumulator) Add(runs []AssistStatsRun) {
	if a.total == nil {
		a.total = newAssistAccumulator()
		a.repos = map[string]*assistAccumulator{}
	}
	for _, r := range runs {
		repo := a.repos[r.Run.Repo]
		if repo == nil {
			repo = newAssistAccumulator()
			a.repos[r.Run.Repo] = repo
		}
		if !r.Run.Origin.AssistRequested && !r.Run.Origin.HasAssistance() {
			continue
		}
		holds := r.recordedHolds()
		a.total.add(r, holds)
		repo.add(r, holds)
	}
}

// Result returns the same exact medians as aggregating all pages together.
func (a *AssistStatsAccumulator) Result() (model.AssistStatsCounts, []model.AssistRepoStats) {
	if a.total == nil {
		a.Add(nil)
	}
	out := []model.AssistRepoStats{}
	for repo, v := range a.repos {
		out = append(out, model.AssistRepoStats{Repo: repo, AssistStatsCounts: v.result()})
	}
	slices.SortFunc(out, func(a, b model.AssistRepoStats) int { return cmp.Compare(a.Repo, b.Repo) })
	return a.total.result(), out
}

// AggregateAssistStats derives totals and repository breakdowns from the same facts.
func AggregateAssistStats(runs []AssistStatsRun) (model.AssistStatsCounts, []model.AssistRepoStats) {
	var a AssistStatsAccumulator
	a.Add(runs)
	return a.Result()
}

func newAssistAccumulator() *assistAccumulator {
	return &assistAccumulator{notOffered: map[string]int{}, unrecorded: map[string]int{}, refusals: map[string]int{}, savedUnknown: map[string]int{}, savedMethods: map[string]int{}, abandonReasons: map[string]int{}}
}

func (a *assistAccumulator) add(f AssistStatsRun, holds []model.AssistCycle) {
	a.failures(f, holds)
	a.cycles(f, holds)
}

func (a *assistAccumulator) failures(f AssistStatsRun, holds []model.AssistCycle) {
	r := f.Run
	r.Assistance.Cycles = holds
	failed := statsFailedSteps(f, holds)
	if len(failed) > 0 {
		a.counts.AssistedFailedRuns++
	}
	for _, e := range r.Admission.Plan.Entries {
		if reason := e.UnarmedReason(); reason != "" {
			a.refusals[reason]++
			if failed[e.Path] {
				a.counts.HoldsNotOffered++
				a.notOffered[reason]++
				delete(failed, e.Path)
			}
		}
	}
	for _, c := range r.Assistance.Cycles {
		delete(failed, c.Step)
	}
	for _, s := range r.Steps {
		if reason := HoldNotOfferedReason(r, s); failed[s.Path] && reason != "" {
			a.counts.HoldsNotOffered++
			a.notOffered[reason]++
			delete(failed, s.Path)
		}
	}
	a.counts.FailedStepsWithoutRecordedHold += len(failed)
	for path := range failed {
		a.unrecorded[unrecordedHoldReason(r, path)]++
	}
}

func statsFailedSteps(f AssistStatsRun, holds []model.AssistCycle) map[string]bool {
	r := f.Run
	failed := map[string]bool{}
	for _, n := range f.Nodes {
		if n.Status == stepmodel.StepFailed || n.Status == stepmodel.StepHeld {
			failed[n.Path] = true
		}
	}
	for _, s := range r.Steps {
		if s.Status == stepmodel.StepFailed || s.Status == stepmodel.StepHeld {
			failed[s.Path] = true
		}
	}
	for _, c := range holds {
		failed[c.Step] = true
	}
	if r.Failure != nil {
		failed[r.Failure.Step] = true
	}
	return failed
}

type statsCycleKey struct {
	node, pod, native string
	generation        int64
}

func statsKey(c model.AssistCycle) statsCycleKey {
	return statsCycleKey{c.NodeID, c.PodUID, c.NativeUID, c.Generation}
}

func (a *assistAccumulator) cycleAudits(f AssistStatsRun) map[statsCycleKey]AssistStatsAudit {
	resumes := map[statsCycleKey]AssistStatsAudit{}
	released := map[statsCycleKey]AssistStatsAudit{}
	for _, v := range f.Audits {
		if v.RefusalReason != "" {
			a.refusals[v.RefusalReason]++
		}
		if v.Cycle == nil {
			continue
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
	a.abandonedHolds(f.Cycles, released)
	a.counts.Resumes += len(resumes)
	return resumes
}

func (a *assistAccumulator) abandonedHolds(cycles []model.AssistCycle, released map[statsCycleKey]AssistStatsAudit) {
	for _, c := range cycles {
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
}

func (a *assistAccumulator) cycles(f AssistStatsRun, holds []model.AssistCycle) {
	resumes := a.cycleAudits(f)
	for _, c := range holds {
		a.counts.HoldsOffered++
		if c.Outcome == "expired" {
			a.counts.ExpiredHolds++
		}
	}
	nodes := map[string]Node{}
	for _, n := range f.Nodes {
		nodes[n.NodeID] = n
	}
	resumed, failedAgain := len(resumes) > 0, false
	for _, c := range f.Cycles {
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
	a.counts.HoldToResumeUnknown += len(resumes)
	if f.Run.Status == stepmodel.RunPassed {
		for range resumes {
			a.unknownSaved("hold cycle identity unmatched")
		}
	}
	if resumed {
		a.resumedRun(f.Run.Status, failedAgain)
	}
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

func savedUnknownReason(r Run, c model.AssistCycle, n Node) string {
	switch {
	case r.StartedAt == nil:
		return "run start missing"
	case n.NodeID == "":
		return "held attempt missing"
	case n.NodeID != c.NodeID || n.Path != c.Step || n.PodUID != c.PodUID:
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
	c.NotOfferedReasons, c.Refusals = reasonCounts(a.notOffered), reasonCounts(a.refusals)
	c.UnrecordedHoldReasons = reasonCounts(a.unrecorded)
	c.TimeSavedUnknownReasons = reasonCounts(a.savedUnknown)
	c.AbandonReasons = reasonCounts(a.abandonReasons)
	if len(a.savedMethods) > 0 {
		c.TimeSavedMethods = reasonCounts(a.savedMethods)
	}
	c.HoldToResumeSamples, c.TimeSavedResumes = len(a.waits), len(a.saved)
	c.HoldToResumeSeconds, c.MedianTimeSavedSeconds = medianSeconds(a.waits), medianSeconds(a.saved)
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
	out := []model.AssistReasonCount{}
	for reason, count := range m {
		out = append(out, model.AssistReasonCount{Reason: reason, Count: count})
	}
	slices.SortFunc(out, func(a, b model.AssistReasonCount) int { return cmp.Compare(a.Reason, b.Reason) })
	return out
}

func medianSeconds(v []float64) *float64 {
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
