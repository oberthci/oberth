package stateport

import (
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
	// ProjectText applies the caller's disclosure rules. A nil projector
	// only permits matching stable run identifiers and repository metadata.
	ProjectText func(stepmodel.RunSummary, string) (reason, detail string) `json:"-"`
}

func ValidRunListView(view string) bool {
	switch view {
	case "", "all", "running", "held", "failed-today", "passed-today":
		return true
	}
	return false
}

// Today counts active (queued/running, including overnight) runs and runs
// finished since TodaySince, independently of the selected view and paging.
type RunListCounts struct {
	Today        *int           `json:"today,omitempty"`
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

// RunListMetadata is the durable part of a run summary needed for faceting.
type RunListMetadata struct {
	ScheduleSkipped bool                `json:"schedule_skipped,omitempty"`
	ID              string              `json:"id"`
	Repo            string              `json:"repo"`
	Ref             string              `json:"ref"`
	CommitSHA       string              `json:"commit_sha"`
	Status          stepmodel.RunStatus `json:"status"`
	FinishedAt      *time.Time          `json:"finished_at"`
}

// RunListOrigin retains the actor and the native hold identity.
type RunListOrigin struct {
	Actor           string `json:"actor"`
	AssistRequested bool   `json:"assist_requested"`
	WorkflowName    string `json:"workflow_name"`
	WorkflowUID     string `json:"workflow_uid"`
	ResumedFrom     string `json:"resumed_from"`
	ResumeUID       string `json:"resume_uid"`
}

type RunListCandidate struct {
	RunListMetadata
	RunListOrigin
	Sequence, Revision int64
	PatchActors        []string
	Patched            bool
}

func (r RunListCandidate) holdRun() Run {
	return Run{
		Sequence: r.Sequence, Revision: r.Revision,
		RunSummary: stepmodel.RunSummary{ID: r.ID, Repo: r.Repo, Ref: r.Ref, Status: r.Status, FinishedAt: r.FinishedAt},
		Origin: model.RunOrigin{RunCause: model.RunCause{Actor: r.Actor, AssistRequested: r.AssistRequested},
			WorkflowName: r.WorkflowName, WorkflowUID: r.WorkflowUID, ResumedFrom: r.ResumedFrom, ResumeUID: r.ResumeUID},
	}
}

func (f RunListFilter) matchesSelectors(r RunListCandidate) bool {
	return strings.Contains(strings.ToLower(r.Ref), strings.ToLower(f.Branch)) &&
		(f.Agent == "" || strings.EqualFold(f.Agent, r.Actor) ||
			slices.ContainsFunc(r.PatchActors, func(a string) bool { return strings.EqualFold(f.Agent, a) }))
}

func (f RunListFilter) matchesWords(r RunListCandidate, reason, detail string) bool {
	return model.ListWordsMatch(f.Words, r.Repo, r.Ref, r.ID, r.CommitSHA, reason, detail)
}

// NeedsText selects scoped rows whose identifiers cannot satisfy the query.
// A caller without a projector cannot search stored reasons or details.
func (f RunListFilter) NeedsText(r RunListCandidate) bool {
	return f.ProjectText != nil && f.matchesSelectors(r) && !f.matchesWords(r, "", "")
}

// MatchesProjectedText passes stored diagnostic facts through the caller's
// projection. The caller retains only the match result for this read.
func (f RunListFilter) MatchesProjectedText(r RunListCandidate, raw stepmodel.RunSummary) bool {
	raw.Status, raw.FinishedAt = r.Status, r.FinishedAt
	reason, detail := f.ProjectText(raw, r.holdRun().Origin.NativeUID())
	return f.matchesWords(r, reason, detail)
}

func (f RunListFilter) matchesView(view string, held bool) bool {
	return f.View == "" || f.View == "all" || f.View == "held" && held || f.View == view
}

func (f RunListFilter) runView(r RunListCandidate, held bool) string {
	switch {
	case !held && (r.Status == stepmodel.RunQueued || r.Status == stepmodel.RunRunning):
		return "running"
	case !f.TodaySince.IsZero() && r.FinishedAt != nil && !r.FinishedAt.Before(f.TodaySince):
		switch r.Status {
		case stepmodel.RunFailed:
			return "failed-today"
		case stepmodel.RunPassed:
			if !r.ScheduleSkipped {
				return "passed-today"
			}
		}
	}
	return ""
}

// SelectRunList counts from the same authorized candidates it places in the page.
// Candidates are ordered by descending sequence.
// The live hold predicate is evaluated once per matching candidate.
func (f RunListFilter) SelectRunList(candidates []RunListCandidate, cursor int64, textMatches map[int64]bool, held func(Run) bool) ([]int64, RunListPage) {
	page := RunListPage{Counts: RunListCounts{
		Views:        map[string]int{"all": 0, "running": 0, "held": 0},
		Repositories: map[string]int{},
	}}
	if !f.TodaySince.IsZero() {
		page.Counts.Views["failed-today"], page.Counts.Views["passed-today"] = 0, 0
		page.Counts.Today = new(int)
	}
	selected := []int64{}
	repos, agents := map[string]bool{}, map[string]bool{}
	for _, row := range candidates {
		repos[row.Repo] = true
		addRunListAgents(agents, row)
		if !f.matchesSelectors(row) || !textMatches[row.Sequence] && !f.matchesWords(row, "", "") {
			continue
		}
		hold := held(row.holdRun())
		view := f.runView(row, hold)
		inRepo := f.SelectedRepos == nil || slices.Contains(f.SelectedRepos, row.Repo)
		if inRepo {
			countRunListViews(page.Counts.Views, view, hold)
			if page.Counts.Today != nil && row.inDay(f.TodaySince) {
				*page.Counts.Today++
			}
		}
		if f.matchesView(view, hold) {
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

func (r RunListMetadata) inDay(since time.Time) bool {
	return r.Status == "queued" || r.Status == "running" || r.FinishedAt != nil && !r.FinishedAt.Before(since)
}

func countRunListViews(counts map[string]int, view string, held bool) {
	counts["all"]++
	if view != "" {
		counts[view]++
	}
	if held {
		counts["held"]++
	}
}

func addRunListAgents(agents map[string]bool, row RunListCandidate) {
	if row.Actor != "" {
		agents[row.Actor] = true
	}
	for _, patcher := range row.PatchActors {
		if patcher != "" {
			agents[patcher] = true
		}
	}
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

// RunListHoldObserver retains unrestricted observers when no bound is supplied.
// A service can use its existing native-hold window to avoid observing history.
func RunListHoldObserver(since *time.Time, held func(Run) bool) func(Run) bool {
	return func(r Run) bool {
		return r.WithinRunListHoldScope(since) && held(r)
	}
}

// WithinRunListHoldScope includes every run when no observation bound is supplied.
func (r Run) WithinRunListHoldScope(since *time.Time) bool {
	return since == nil || r.HoldCandidate() && r.WithinHoldWindow(*since)
}
