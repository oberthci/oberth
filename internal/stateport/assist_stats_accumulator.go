package stateport

import (
	"cmp"
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// AssistStatsAccumulator retains exact duration samples without run evidence.
type AssistStatsAccumulator struct {
	total   *assistAccumulator
	repos   map[string]*assistAccumulator
	window  AssistStatsFilter
	history []statsRunHistory
	holds   []model.AssistStatsHold
}

func NewAssistStatsAccumulator(f AssistStatsFilter) AssistStatsAccumulator {
	return AssistStatsAccumulator{window: f}
}

// Add includes only complete runs, returning the accepted prefix length. A run's
// work is computed once and committed to both totals and its repository together.
func (a *AssistStatsAccumulator) Add(ctx context.Context, runs []AssistStatsRun) (int, error) {
	if a.total == nil {
		a.total = newAssistAccumulator()
		a.repos = map[string]*assistAccumulator{}
	}
	for i, r := range runs {
		if err := ctx.Err(); err != nil {
			return i, err
		}
		selected := a.window.RunID != "" && a.window.RunID == r.Run.ID
		delta, history, holds, err := assistContribution(ctx, r, a.window.ExcludePlanted, selected)
		if err != nil {
			return i, err
		}
		if err := ctx.Err(); err != nil {
			return i, err
		}
		if !history.created.IsZero() && history.line.ref != "" {
			a.history = append(a.history, history)
		}
		if selected {
			a.holds = holds
		}
		if a.window.RunID != "" && !selected {
			continue
		}
		a.mergeRun(r.Run.Repo, delta)
	}
	return len(runs), ctx.Err()
}

func (a *AssistStatsAccumulator) mergeRun(repository string, delta *assistAccumulator) {
	repo := a.repos[repository]
	if repo == nil {
		repo = newAssistAccumulator()
		a.repos[repository] = repo
	}
	a.total.merge(delta)
	repo.merge(delta)
}

func assistContribution(ctx context.Context, r AssistStatsRun, excludePlanted, selected bool) (*assistAccumulator, statsRunHistory, []model.AssistStatsHold, error) {
	delta := newAssistAccumulator()
	delta.counts.WindowRunCount = 1
	var original *AssistStatsRun
	var planted int
	if excludePlanted {
		unfiltered := r
		r, planted = r.withoutPlantedHolds()
		if planted > 0 {
			original = &unfiltered
		}
		delta.counts.PlantedHoldsExcluded = planted
	}
	if len(r.Cycles) == 0 && planted == 0 {
		delta.runDuration(r.Run)
	}
	history := newStatsRunHistory(r.Run)
	if !r.Run.Origin.AssistRequested && !r.Run.Origin.HasAssistance() {
		return delta, history, nil, nil
	}
	holds, err := r.recordedHolds(ctx)
	if err != nil {
		return nil, history, nil, err
	}
	if err = delta.failures(ctx, r, holds); err != nil {
		return nil, history, nil, err
	}
	receipts := r.holdEndReceipts()
	resumes, err := delta.cycles(ctx, r, holds, statsCycleEvidence{original: original, receipts: receipts})
	if err != nil {
		return nil, history, nil, err
	}
	history.observeHolds(r, holds, planted, delta.counts.FailedSteps)
	history.observeRepairs(r.Cycles, resumes, receipts)
	delta.activity(r.Run)
	releases, err := r.statsReleases(ctx, receipts)
	if err != nil {
		return nil, history, nil, err
	}
	delta.countReleases(releases)
	records := r.statsHoldRecords(holds, statsHoldOutcomes{releases: releases, passCauses: delta.passCauses, receipts: receipts}, selected)
	for _, record := range records {
		delta.outcomeCauses[record.Cause]++
	}
	return delta, history, records, nil
}

// AddHistory completes the answer using only the already loaded run cohort.
func (a *AssistStatsAccumulator) AddHistory(out *model.AssistStats) {
	out.Definitions = assistStatDefinitions()
	out.Holds = a.holds
	out.RunID, out.ExcludePlanted = a.window.RunID, a.window.ExcludePlanted
	out.RedToGreen, out.RepairedRuns = summarizeStatsHistory(a.history, a.window.RunID, a.window.Until)
}

func (a *assistAccumulator) runDuration(r Run) {
	if r.Origin.HasAssistance() || r.Status != stepmodel.RunPassed && r.Status != stepmodel.RunFailed {
		return
	}
	if r.StartedAt == nil || r.FinishedAt == nil || r.FinishedAt.Before(*r.StartedAt) {
		return
	}
	a.runMinutes = append(a.runMinutes, r.FinishedAt.Sub(*r.StartedAt).Minutes())
}

func (a *assistAccumulator) merge(v *assistAccumulator) {
	a.counts.WindowRunCount += v.counts.WindowRunCount
	a.counts.PlantedHoldsExcluded += v.counts.PlantedHoldsExcluded
	a.counts.HoldsWithPatchOrResume += v.counts.HoldsWithPatchOrResume
	a.counts.PassesWithNewPatch += v.counts.PassesWithNewPatch
	a.counts.PassesWithUnchangedPatch += v.counts.PassesWithUnchangedPatch
	a.counts.PassesWithoutPatch += v.counts.PassesWithoutPatch
	a.counts.AssistedFailedRuns += v.counts.AssistedFailedRuns
	a.counts.HoldsOffered += v.counts.HoldsOffered
	a.counts.HoldsOpened += v.counts.HoldsOpened
	a.counts.HoldsWithExecPatchOrResume += v.counts.HoldsWithExecPatchOrResume
	a.counts.HoldsOnlyOpened += v.counts.HoldsOnlyOpened
	a.counts.HoldsNotOpenedTold += v.counts.HoldsNotOpenedTold
	a.counts.HoldsNotOpenedUntold += v.counts.HoldsNotOpenedUntold
	a.counts.HoldsNotOpened += v.counts.HoldsNotOpened
	a.counts.CancelledWhileHeld += v.counts.CancelledWhileHeld
	a.counts.SupersededWhileHeld += v.counts.SupersededWhileHeld
	a.counts.FailedStepsWithoutRecordedHold += v.counts.FailedStepsWithoutRecordedHold
	a.counts.HoldsNotOffered += v.counts.HoldsNotOffered
	a.counts.HoldClaims += v.counts.HoldClaims
	a.counts.HoldsEndedOverExpected += v.counts.HoldsEndedOverExpected
	a.counts.ExecSessions += v.counts.ExecSessions
	a.counts.Resumes += v.counts.Resumes
	a.counts.HoldsResumed += v.counts.HoldsResumed
	a.counts.HoldsFailed += v.counts.HoldsFailed
	a.counts.HoldsPassed += v.counts.HoldsPassed
	a.counts.MinutesNotRepeatedSamples += v.counts.MinutesNotRepeatedSamples
	a.counts.MinutesNotRepeatedUnknown += v.counts.MinutesNotRepeatedUnknown
	if v.counts.MinutesNotRepeated != nil {
		if a.counts.MinutesNotRepeated == nil {
			a.counts.MinutesNotRepeated = new(float64)
		}
		*a.counts.MinutesNotRepeated += *v.counts.MinutesNotRepeated
	}
	a.counts.ResumedPassedRuns += v.counts.ResumedPassedRuns
	a.counts.ResumedFailedRuns += v.counts.ResumedFailedRuns
	a.counts.ResumedUnknownRuns += v.counts.ResumedUnknownRuns
	a.counts.RefusalCount += v.counts.RefusalCount
	a.counts.PatchesCaptured += v.counts.PatchesCaptured
	a.counts.ReleasedHolds += v.counts.ReleasedHolds
	a.counts.ExpiredHolds += v.counts.ExpiredHolds
	a.counts.HoldToResumeUnknown += v.counts.HoldToResumeUnknown
	a.counts.FailedSteps += v.counts.FailedSteps
	a.counts.StepsContinued += v.counts.StepsContinued
	a.counts.SuccessfulContinuations += v.counts.SuccessfulContinuations
	for _, pair := range [][2]map[string]int{{a.outcomeCauses, v.outcomeCauses}, {a.expiredReasons, v.expiredReasons}, {a.notPickedUp, v.notPickedUp}, {a.notOffered, v.notOffered}, {a.unrecorded, v.unrecorded}, {a.refusals, v.refusals}, {a.abandonReasons, v.abandonReasons}, {a.fromSteps, v.fromSteps}} {
		for reason, count := range pair[1] {
			pair[0][reason] += count
		}
	}
	a.mergeActivity(v)
	a.mergeAgents(v)
	a.waits = append(a.waits, v.waits...)
	a.runMinutes = append(a.runMinutes, v.runMinutes...)
}

// Result returns the same exact medians as aggregating all pages together.
func (a *AssistStatsAccumulator) Result() (model.AssistStatsCounts, []model.AssistRepoStats) {
	if a.total == nil {
		a.total = newAssistAccumulator()
		a.repos = map[string]*assistAccumulator{}
	}
	out := []model.AssistRepoStats{}
	for repo, v := range a.repos {
		out = append(out, model.AssistRepoStats{Repo: repo, AssistStatsCounts: v.result()})
	}
	slices.SortFunc(out, func(a, b model.AssistRepoStats) int { return cmp.Compare(a.Repo, b.Repo) })
	return a.total.result(), out
}
