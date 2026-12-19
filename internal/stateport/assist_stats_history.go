package stateport

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type statsLine struct{ repo, ref string }

type statsRunHistory struct {
	created, ended, red                 time.Time
	id                                  string
	line                                statsLine
	sequence                            int64
	passed, passingResume, clean, isRed bool
}

// Trial and landing share a line when they name the same landing number.
func statsLineFor(r Run) statsLine {
	ref := strings.TrimPrefix(r.Ref, "refs/heads/")
	if base, trial := strings.CutSuffix(ref, "-trial"); trial {
		number, landing := strings.CutPrefix(base, "land/")
		if _, err := strconv.ParseUint(number, 10, 64); landing && err == nil {
			ref = base
		}
	}
	return statsLine{r.Repo, ref}
}

func newStatsRunHistory(r Run) statsRunHistory {
	h := statsRunHistory{id: r.ID, line: statsLineFor(r), created: r.CreatedAt, sequence: r.Sequence}
	if r.FinishedAt != nil {
		h.ended = *r.FinishedAt
	}
	h.passed = r.Status == stepmodel.RunPassed
	h.clean = !r.Origin.HasAssistance() && !h.ended.IsZero() && (h.passed || r.Status == stepmodel.RunFailed || r.Status == stepmodel.RunCancelled)
	h.isRed = r.Status == stepmodel.RunFailed
	if h.isRed {
		h.red = h.ended
	}
	return h
}

func (h *statsRunHistory) observeHolds(f AssistStatsRun, holds []model.AssistCycle, counts model.AssistStatsCounts, planted int) {
	h.passingResume = counts.HoldsPassed > 0
	h.clean = h.clean && len(holds) == 0 && planted == 0
	if len(holds) == 0 {
		if planted > 0 && counts.FailedSteps == 0 {
			h.isRed = false
		}
		return
	}
	h.isRed = true
	h.red = cmp.Or(firstStatsHoldFailure(f, holds), h.ended)
}

func firstStatsHoldFailure(f AssistStatsRun, holds []model.AssistCycle) time.Time {
	told, claimed := map[statsCycleKey]time.Time{}, map[statsCycleKey]time.Time{}
	for _, audit := range f.Audits {
		if audit.Cycle == nil || audit.RefusalReason != "" {
			continue
		}
		switch audit.Cycle.Operation {
		case "told":
			key := audit.key()
			told[key] = earlierHoldTime(told[key], audit.At)
		case "claim":
			key := audit.key()
			claimed[key] = earlierHoldTime(claimed[key], audit.At)
		}
	}
	var red time.Time
	for _, c := range holds {
		key := statsKey(c)
		red = earlierHoldTime(red, cmp.Or(f.holdStartedAt(c), told[key], claimed[key]))
	}
	return red
}

type statsEpisode struct {
	start                   time.Time
	passingResume, selected bool
}

type statsHistoryResult struct {
	open          int
	with, without []float64
}

func summarizeStatsHistory(runs []statsRunHistory, id string, until time.Time) (model.RedToGreenStats, []model.RepairedRunStats) {
	slices.SortFunc(runs, func(a, b statsRunHistory) int {
		return cmp.Or(a.created.Compare(b.created), cmp.Compare(a.sequence, b.sequence))
	})
	result := statsHistoryResult{}
	episodes := map[statsLine]statsEpisode{}
	for _, r := range runs {
		result.observe(episodes, r, id, until)
	}
	for _, episode := range episodes {
		if episode.selected {
			result.open++
		}
	}
	repaired := statsRepairedRuns(runs, id, until)
	return model.RedToGreenStats{
		Open:          result.open,
		WithResume:    redToGreenGroup(result.with),
		WithoutResume: redToGreenGroup(result.without),
		All:           redToGreenGroup(append(slices.Clone(result.with), result.without...)),
	}, repaired
}

func (a *statsHistoryResult) observe(lines map[statsLine]statsEpisode, r statsRunHistory, id string, until time.Time) {
	episode, red := lines[r.line]
	if !red && r.isRed {
		episode.start, red = r.red, true
	}
	if !red {
		return
	}
	episode.selected = episode.selected || id == "" || id == r.id
	episode.passingResume = episode.passingResume || r.passingResume
	if episode.canClose(r, until) {
		delete(lines, r.line)
		if episode.selected {
			a.closeEpisode(episode, r.ended)
		}
		return
	}
	lines[r.line] = episode
}

func (e statsEpisode) canClose(r statsRunHistory, until time.Time) bool {
	return r.clean && r.passed && !r.ended.After(until) && !e.start.IsZero() && !r.ended.Before(e.start)
}

func (a *statsHistoryResult) closeEpisode(episode statsEpisode, end time.Time) {
	minutes := end.Sub(episode.start).Minutes()
	if episode.passingResume {
		a.with = append(a.with, minutes)
	} else {
		a.without = append(a.without, minutes)
	}
}

func redToGreenGroup(minutes []float64) model.RedToGreenGroup {
	return model.RedToGreenGroup{Episodes: len(minutes), MedianMinutes: statsMedian(minutes)}
}

func statsRepairedRuns(runs []statsRunHistory, id string, until time.Time) []model.RepairedRunStats {
	repaired := []model.RepairedRunStats{}
	following := map[statsLine]statsRunHistory{}
	for _, r := range slices.Backward(runs) {
		if r.passingResume && (id == "" || id == r.id) {
			next, ok := following[r.line]
			row := model.RepairedRunStats{RunID: r.id}
			if ok {
				row.NextCleanRunID, row.NextCleanRunPassed = next.id, new(next.passed)
			}
			repaired = append(repaired, row)
		}
		if r.clean && !r.ended.After(until) {
			following[r.line] = r
		}
	}
	return repaired
}
