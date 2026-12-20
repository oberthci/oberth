package stateport

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// RunListFilter keeps authorized repositories independent of the repo facet.
type RunListFilter struct {
	RunFilter
	SelectedRepos              []string
	View, Branch, Agent, Words string
	TodaySince                 time.Time
}

func ValidRunListView(view string) bool {
	switch view {
	case "", "all", "running", "held", "failed-today", "passed-today":
		return true
	}
	return false
}

type RunListCounts struct {
	Views        map[string]int `json:"views"`
	Repositories map[string]int `json:"repositories"`
}

type RunListSuggestions struct {
	Repos  []string `json:"repos"`
	Agents []string `json:"agents"`
}

type RunListPage struct {
	Suggestions   RunListSuggestions
	Counts        RunListCounts
	Runs          []Run
	Total, Offset int
}

type RunListCandidate struct {
	Run
	PatchActors []string
	Patched     bool
}

func (f RunListFilter) matches(r RunListCandidate) bool {
	if !strings.Contains(strings.ToLower(r.Ref), strings.ToLower(f.Branch)) {
		return false
	}
	if f.Agent != "" && !strings.EqualFold(f.Agent, r.Origin.Actor) &&
		!slices.ContainsFunc(r.PatchActors, func(a string) bool { return strings.EqualFold(f.Agent, a) }) {
		return false
	}
	commit := ""
	if r.CommitSHA != nil {
		commit = *r.CommitSHA
	}
	return model.ListWordsMatch(f.Words, r.Repo, r.Ref, r.DisplayReason, r.Detail, r.ID, commit)
}

func (f RunListFilter) matchesView(view string) bool {
	return f.View == "" || f.View == "all" || f.View == view
}

func (f RunListFilter) runView(r Run, held bool) string {
	switch {
	case held:
		return "held"
	case r.Status == stepmodel.RunQueued || r.Status == stepmodel.RunRunning:
		return "running"
	case !f.TodaySince.IsZero() && r.FinishedAt != nil && !r.FinishedAt.Before(f.TodaySince):
		switch r.Status {
		case stepmodel.RunFailed:
			return "failed-today"
		case stepmodel.RunPassed:
			return "passed-today"
		}
	}
	return ""
}

// SelectRunList counts from the same authorized candidates it places in the page.
// The live hold predicate is evaluated once per matching candidate.
func SelectRunList(f RunListFilter, candidates []RunListCandidate, cursor int64, held func(Run) bool) ([]int64, RunListPage) {
	page := RunListPage{Counts: RunListCounts{
		Views:        map[string]int{"all": 0, "running": 0, "held": 0, "failed-today": 0, "passed-today": 0},
		Repositories: map[string]int{},
	}}
	selected := []int64{}
	repos, agents := map[string]bool{}, map[string]bool{}
	slices.SortFunc(candidates, func(a, b RunListCandidate) int { return cmp.Compare(b.Sequence, a.Sequence) })
	for _, row := range candidates {
		repos[row.Repo] = true
		if row.Origin.Actor != "" {
			agents[row.Origin.Actor] = true
		}
		for _, patcher := range row.PatchActors {
			if patcher != "" {
				agents[patcher] = true
			}
		}
		if !f.matches(row) {
			continue
		}
		view := f.runView(row.Run, held(row.Run))
		inRepo := f.SelectedRepos == nil || slices.Contains(f.SelectedRepos, row.Repo)
		if inRepo {
			page.Counts.Views["all"]++
			if view != "" {
				page.Counts.Views[view]++
			}
		}
		if f.matchesView(view) {
			page.Counts.Repositories[row.Repo]++
			if inRepo {
				selected = append(selected, row.Sequence)
			}
		}
	}
	page.Suggestions = RunListSuggestions{Repos: append([]string{}, slices.Sorted(maps.Keys(repos))...), Agents: append([]string{}, slices.Sorted(maps.Keys(agents))...)}
	page.Total = len(selected)
	start, end := runListWindow(selected, cursor, f.Limit, f.Newer)
	page.Offset = start
	return selected[start:end], page
}

func runListWindow(sequences []int64, cursor int64, limit int, newer bool) (int, int) {
	if newer {
		end := 0
		for end < len(sequences) && sequences[end] > cursor {
			end++
		}
		return max(0, end-limit), end
	}
	start := 0
	for cursor > 0 && start < len(sequences) && sequences[start] >= cursor {
		start++
	}
	return start, min(len(sequences), start+limit)
}
