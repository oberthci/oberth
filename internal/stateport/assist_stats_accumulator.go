package stateport

import (
	"cmp"
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/model"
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
		delta := newAssistAccumulator()
		if r.Run.Origin.AssistRequested || r.Run.Origin.HasAssistance() {
			holds, err := r.recordedHolds(ctx)
			if err != nil {
				return i, err
			}
			if err = delta.failures(ctx, r, holds); err != nil {
				return i, err
			}
			if err = delta.cycles(ctx, r, holds); err != nil {
				return i, err
			}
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

func (a *assistAccumulator) merge(v *assistAccumulator) {
	a.counts.AssistedFailedRuns += v.counts.AssistedFailedRuns
	a.counts.HoldsOffered += v.counts.HoldsOffered
	a.counts.FailedStepsWithoutRecordedHold += v.counts.FailedStepsWithoutRecordedHold
	a.counts.HoldsNotOffered += v.counts.HoldsNotOffered
	a.counts.ExecSessions += v.counts.ExecSessions
	a.counts.Resumes += v.counts.Resumes
	a.counts.ResumedPassedRuns += v.counts.ResumedPassedRuns
	a.counts.ResumedFailedRuns += v.counts.ResumedFailedRuns
	a.counts.ResumedUnknownRuns += v.counts.ResumedUnknownRuns
	a.counts.PatchesCaptured += v.counts.PatchesCaptured
	a.counts.ReleasedHolds += v.counts.ReleasedHolds
	a.counts.ExpiredHolds += v.counts.ExpiredHolds
	a.counts.HoldToResumeUnknown += v.counts.HoldToResumeUnknown
	a.counts.TimeSavedUnknown += v.counts.TimeSavedUnknown
	for _, pair := range [][2]map[string]int{{a.notOffered, v.notOffered}, {a.unrecorded, v.unrecorded}, {a.refusals, v.refusals}, {a.savedUnknown, v.savedUnknown}, {a.savedMethods, v.savedMethods}, {a.abandonReasons, v.abandonReasons}} {
		for reason, count := range pair[1] {
			pair[0][reason] += count
		}
	}
	a.waits = append(a.waits, v.waits...)
	a.saved = append(a.saved, v.saved...)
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

// AggregateAssistStats derives totals and repository breakdowns from in-memory facts.
// Request readers use Add with their request context.
func AggregateAssistStats(runs []AssistStatsRun) (model.AssistStatsCounts, []model.AssistRepoStats) {
	var a AssistStatsAccumulator
	_, _ = a.Add(context.Background(), runs)
	return a.Result()
}
