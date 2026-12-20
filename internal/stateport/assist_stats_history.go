package stateport

import (
	"cmp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type statsLine struct{ repo, ref string }

type statsRunHistory struct {
	created, ended, red  time.Time
	id                   string
	line                 statsLine
	sequence             int64
	passed, clean, isRed bool
	repairs              []statsRepair
}

type statsRepair struct {
	accepted, completed time.Time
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

func (h *statsRunHistory) observeHolds(f AssistStatsRun, holds []model.AssistCycle, planted, failedSteps int) {
	h.clean = h.clean && len(holds) == 0 && planted == 0
	if len(holds) == 0 {
		if planted > 0 && failedSteps == 0 {
			h.isRed = false
		}
		return
	}
	h.isRed = true
	h.red = cmp.Or(firstStatsHoldFailure(f, holds), h.ended)
}

func (h *statsRunHistory) observeRepairs(cycles []model.AssistCycle, resumes map[statsCycleKey]AssistStatsAudit, receipts holdEndReceipts) {
	for _, c := range cycles {
		if resume, ok := resumes[statsKey(c)]; ok && receipts.outcome(c) == stepmodel.HoldResumedPassed {
			completed := resume.At
			if c.FinishedAt != nil && c.FinishedAt.After(completed) {
				completed = *c.FinishedAt
			}
			h.repairs = append(h.repairs, statsRepair{accepted: resume.At, completed: completed})
		}
	}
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

type statsHistoryKind int

const (
	statsRed statsHistoryKind = iota
	statsResume
	statsCleanFinish
)

type statsHistoryEvent struct {
	at, accepted time.Time
	run          *statsRunHistory
	kind         statsHistoryKind
}

// Failure, passing repair, and green at the same clock tick belong to one episode.
func statsHistoryEvents(runs []statsRunHistory, until time.Time) []statsHistoryEvent {
	var events []statsHistoryEvent
	for i := range runs {
		r := &runs[i]
		if r.isRed && (r.red.IsZero() || !r.red.After(until)) {
			events = append(events, statsHistoryEvent{at: cmp.Or(r.red, r.created), run: r, kind: statsRed})
		}
		for _, repair := range r.repairs {
			if !repair.accepted.IsZero() && !repair.completed.After(until) {
				events = append(events, statsHistoryEvent{at: repair.completed, accepted: repair.accepted, run: r, kind: statsResume})
			}
		}
		if r.clean && !r.ended.After(until) {
			events = append(events, statsHistoryEvent{at: r.ended, run: r, kind: statsCleanFinish})
		}
	}
	slices.SortStableFunc(events, func(a, b statsHistoryEvent) int {
		return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.kind, b.kind))
	})
	return events
}

func summarizeStatsHistory(runs []statsRunHistory, id string, until time.Time) (model.RedToGreenStats, []model.RepairedRunStats) {
	slices.SortFunc(runs, func(a, b statsRunHistory) int {
		return cmp.Or(a.created.Compare(b.created), cmp.Compare(a.sequence, b.sequence))
	})
	result := statsHistoryResult{}
	episodes := map[statsLine]statsEpisode{}
	clean := map[statsLine][]*statsRunHistory{}
	for _, event := range statsHistoryEvents(runs, until) {
		result.observe(episodes, event, id)
		if event.kind == statsCleanFinish {
			line := event.run.line
			clean[line] = append(clean[line], event.run)
		}
	}
	for _, episode := range episodes {
		if episode.selected {
			result.open++
		}
	}
	return model.RedToGreenStats{
		Open:          result.open,
		WithResume:    redToGreenGroup(result.with),
		WithoutResume: redToGreenGroup(result.without),
		All:           redToGreenGroup(append(slices.Clone(result.with), result.without...)),
	}, statsRepairedRuns(runs, clean, id)
}

func (a *statsHistoryResult) observe(lines map[statsLine]statsEpisode, event statsHistoryEvent, id string) {
	r := event.run
	episode, red := lines[r.line]
	if !red {
		if event.kind != statsRed {
			return
		}
		episode.start = r.red
	}
	episode.selected = episode.selected || id == "" || id == r.id
	switch event.kind {
	case statsResume:
		if event.accepted.Before(episode.start) {
			return
		}
		episode.passingResume = true
	case statsCleanFinish:
		if !r.passed || episode.start.IsZero() {
			return
		}
		delete(lines, r.line)
		if episode.selected {
			a.closeEpisode(episode, event.at)
		}
		return
	}
	lines[r.line] = episode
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

func statsRepairedRuns(runs []statsRunHistory, clean map[statsLine][]*statsRunHistory, id string) []model.RepairedRunStats {
	repaired := []model.RepairedRunStats{}
	for _, r := range slices.Backward(runs) {
		if len(r.repairs) == 0 || id != "" && id != r.id {
			continue
		}
		row := model.RepairedRunStats{RunID: r.id}
		if next := nextCleanAfterRepair(r.repairs, clean[r.line]); next != nil {
			row.NextCleanRunID, row.NextCleanRunPassed = next.id, new(next.passed)
		}
		repaired = append(repaired, row)
	}
	return repaired
}

func nextCleanAfterRepair(repairs []statsRepair, clean []*statsRunHistory) *statsRunHistory {
	var completed time.Time
	for _, repair := range repairs {
		if repair.completed.IsZero() {
			return nil
		}
		if repair.completed.After(completed) {
			completed = repair.completed
		}
	}
	i := sort.Search(len(clean), func(i int) bool { return clean[i].ended.After(completed) })
	if i < len(clean) {
		return clean[i]
	}
	return nil
}
