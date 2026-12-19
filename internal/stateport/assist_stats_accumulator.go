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
	total *assistAccumulator
	repos map[string]*assistAccumulator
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
		delta, err := assistContribution(ctx, r)
		if err != nil {
			return i, err
		}
		if delta == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return i, err
		}
		repo := a.repos[r.Run.Repo]
		if repo == nil {
			repo = newAssistAccumulator()
			a.repos[r.Run.Repo] = repo
		}
		a.total.merge(delta)
		repo.merge(delta)
	}
	return len(runs), ctx.Err()
}

func assistContribution(ctx context.Context, r AssistStatsRun) (*assistAccumulator, error) {
	delta := newAssistAccumulator()
	if len(r.Cycles) == 0 {
		delta.runDuration(r.Run)
	}
	if !r.Run.Origin.AssistRequested && !r.Run.Origin.HasAssistance() {
		if len(delta.runMinutes) == 0 {
			return nil, nil
		}
		return delta, nil
	}
	holds, err := r.recordedHolds(ctx)
	if err != nil {
		return nil, err
	}
	if err = delta.failures(ctx, r, holds); err != nil {
		return nil, err
	}
	if err = delta.cycles(ctx, r, holds); err != nil {
		return nil, err
	}
	delta.activity(r.Run)
	return delta, nil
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
	a.counts.PatchesCaptured += v.counts.PatchesCaptured
	a.counts.ReleasedHolds += v.counts.ReleasedHolds
	a.counts.ExpiredHolds += v.counts.ExpiredHolds
	a.counts.HoldToResumeUnknown += v.counts.HoldToResumeUnknown
	a.counts.FailedSteps += v.counts.FailedSteps
	a.counts.StepsContinued += v.counts.StepsContinued
	a.counts.SuccessfulContinuations += v.counts.SuccessfulContinuations
	for _, pair := range [][2]map[string]int{{a.expiredReasons, v.expiredReasons}, {a.notPickedUp, v.notPickedUp}, {a.notOffered, v.notOffered}, {a.unrecorded, v.unrecorded}, {a.refusals, v.refusals}, {a.abandonReasons, v.abandonReasons}, {a.fromSteps, v.fromSteps}} {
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
