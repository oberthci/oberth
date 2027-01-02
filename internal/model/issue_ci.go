package model

import (
	"slices"
	"strings"
	"time"
)

// CIIssueOutcome supplies admitted native selectors and a recorded run outcome.
// Failure detail stays in the run; the issue carries a bounded summary.
type CIIssueOutcome struct {
	Repo, Ref, RunID, Body string
	Origin, Schedule       string
	Passed                 bool
	At                     time.Time
}

// CITextBytes bounds native CI text independently of export edit headroom.
const CITextBytes = 4096

// WithCIOutcome preserves human ownership and bounded titles on native CI issues.
func (v Issue) WithCIOutcome(p CIIssueOutcome) Issue {
	created := v.CreatedAt
	if created.IsZero() {
		created = p.At
	}
	body := p.Body
	if p.Passed {
		body = v.Body
	}
	if len(body) > CITextBytes {
		runID := p.RunID
		if p.Passed {
			runID = v.CIWorkID
		}
		body = "Read run_get " + runID + " for the complete failure details."
	}
	title := v.Title
	if title == "" || len(title) > CITextBytes {
		title = "CI failed"
	}
	out := Issue{Priority: v.Priority.Default(), Labels: slices.Clone(v.Labels), Milestones: slices.Clone(v.Milestones), ID: v.ID, Revision: v.Revision + 1, Kind: IssueCI, Title: title, ShortTitle: v.ShortTitle, Lock: v.Lock, LastWorker: v.LastWorker.Clone(),
		Body: body, State: IssueOpen, Repo: p.Repo, Branch: p.Ref,
		Upstream: strings.SplitN(p.Repo, "/", 2)[0], Occurrences: v.Occurrences,
		CIOrigin: "ci", CIWorkID: p.RunID, CreatedAt: created, UpdatedAt: p.At}
	if p.Passed {
		out.State = IssueClosed
		out.ClosedAt = &p.At
	} else {
		out.Occurrences++
	}
	if p.Schedule != "" {
		out.CIOrigin, out.Owner = p.Origin, v.Owner
		if v.Title == "" {
			out.Title = "Schedule failed: " + p.Schedule
		}
		out.Body = v.scheduleBody(p)
	}
	return out
}

// Keep one machine-written line. Everything appended by people stays verbatim.
func (v Issue) scheduleBody(p CIIssueOutcome) string {
	notes := v.Body
	if v.CIWorkID != "" && strings.HasPrefix(notes, "[Run "+v.CIWorkID+"]") {
		_, tail, found := strings.Cut(notes, "\n")
		notes = ""
		if found {
			notes = "\n" + tail
		}
	} else if notes != "" {
		notes = "\n\n" + notes
	}
	return p.Body + notes
}
