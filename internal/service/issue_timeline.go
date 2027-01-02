package service

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func (s *Service) PrepareIssueTimeline(ctx context.Context, c apicontract.Caller, q apicontract.IssueTimelineArgs) (apicontract.Call[apicontract.IssueTimeline], error) {
	a, err := s.peopleAllow(ctx, c.Actor, "issue_timeline")
	if err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (apicontract.IssueTimeline, error) {
		return authorizedRead(ctx, s, readAuthority{a, "issue_timeline"}, func(ctx context.Context, a actor.Actor) (apicontract.IssueTimeline, error) {
			return s.issueTimeline(ctx, a, q.ID)
		})
	}), nil
}

func (s *Service) issueTimeline(ctx context.Context, a actor.Actor, id int64) (apicontract.IssueTimeline, error) {
	var empty apicontract.IssueTimeline
	parent, err := s.issue(ctx, a, id)
	if err != nil {
		return empty, err
	}
	if parent.Kind != model.IssueMilestone || parent.Due == "" {
		return empty, refuse(timelineUndated)
	}
	// Fetch the whole scoped family in one list snapshot. Never draw a partial plan.
	f := model.IssueFilter{Milestone: id, IncludeMilestones: true, State: "all", Limit: 200}
	page, err := s.c.People.Issues.ScopedIssues(ctx, issueReadScope(a), f)
	if err != nil {
		return empty, err
	}
	if page.Total > len(page.Issues) {
		return empty, refuse(timelineTooLarge)
	}
	s.observeDelivery(ctx, a, page.Issues)
	return projectTimeline(parent, page.Issues, s.c.Now()), nil
}

func timelineSpan(v model.Issue) apicontract.TimelineSpan {
	return apicontract.TimelineSpan{ID: v.ID, Title: cmp.Or(v.ShortTitle, v.Title), Due: v.Due}
}

// No start is stored. The first due date ends a week, then each distinct
// deadline starts a new interval on the following UTC day.
func timelineBands(parent model.Issue, rows []model.Issue) apicontract.IssueTimeline {
	plan := apicontract.IssueTimeline{Parent: timelineSpan(parent), Bands: []apicontract.TimelineSpan{}, Lanes: []apicontract.TimelineLane{}}
	for _, v := range rows {
		if v.Kind == model.IssueMilestone && slices.Contains(v.Milestones, parent.ID) {
			plan.Bands = append(plan.Bands, timelineSpan(v))
		}
	}
	slices.SortFunc(plan.Bands, func(a, b apicontract.TimelineSpan) int {
		return cmp.Or(cmp.Compare(cmp.Or(a.Due, "~"), cmp.Or(b.Due, "~")), cmp.Compare(a.ID, b.ID))
	})
	first := parent.Due
	if len(plan.Bands) > 0 && plan.Bands[0].Due != "" {
		first = min(first, plan.Bands[0].Due)
	}
	end, _ := time.Parse(time.DateOnly, first)
	start := end.AddDate(0, 0, -6).Format(time.DateOnly)
	plan.Parent.Start = start
	var last string
	for i, b := range plan.Bands {
		if b.Due == "" || b.Due > parent.Due {
			continue
		}
		if last != "" && b.Due != last {
			prev, _ := time.Parse(time.DateOnly, last)
			start = prev.AddDate(0, 0, 1).Format(time.DateOnly)
		}
		plan.Bands[i].Start = start
		last = b.Due
	}
	return plan
}

func projectTimeline(parent model.Issue, rows []model.Issue, now time.Time) apicontract.IssueTimeline {
	plan := timelineBands(parent, rows)
	plan.Today = now.UTC().Format(time.DateOnly)
	plan.RefreshSeconds = int64(now.UTC().Truncate(24*time.Hour).Add(24*time.Hour).Sub(now)/time.Second) + 1
	indices := map[string]int{}
	slices.SortFunc(rows, func(a, b model.Issue) int { return cmp.Compare(a.ID, b.ID) })
	for _, v := range rows {
		span, visible := timelinePlacement(plan, v)
		if !visible {
			continue
		}
		if v.Lock != nil && !v.Lock.RunLive && v.Lock.Live(now) {
			plan.RefreshSeconds = min(plan.RefreshSeconds, v.Lock.Remaining(now))
		}
		owner := timelineOwner(v)
		i, ok := indices[owner]
		if !ok {
			i = len(plan.Lanes)
			indices[owner] = i
			plan.Lanes = append(plan.Lanes, apicontract.TimelineLane{Owner: owner})
		}
		plan.Lanes[i].Issues = append(plan.Lanes[i].Issues, apicontract.TimelineIssue{
			ID: v.ID, Title: cmp.Or(v.ShortTitle, v.Title), Repo: v.Repo, Milestone: span.ID, State: timelineState(v, now),
			Overdue: v.State == model.IssueOpen && span.Due != "" && span.Due < plan.Today,
		})
	}
	slices.SortFunc(plan.Lanes, compareTimelineOwners)
	return plan
}

// Multiple memberships still produce one bar, in the earliest visible child.
func timelinePlacement(plan apicontract.IssueTimeline, v model.Issue) (apicontract.TimelineSpan, bool) {
	if v.Kind == model.IssueMilestone {
		return apicontract.TimelineSpan{}, false
	}
	for _, b := range plan.Bands {
		if slices.Contains(v.Milestones, b.ID) {
			return b, true
		}
	}
	return plan.Parent, slices.Contains(v.Milestones, plan.Parent.ID)
}

func compareTimelineOwners(a, b apicontract.TimelineLane) int {
	if a.Owner == "" || b.Owner == "" {
		return cmp.Compare(len(b.Owner), len(a.Owner))
	}
	return cmp.Compare(a.Owner, b.Owner)
}

func timelineOwner(v model.Issue) string {
	if v.Owner != "" {
		return v.Owner
	}
	for _, label := range v.Labels {
		if owner, ok := strings.CutPrefix(label, "own:"); ok && owner != "" {
			return owner
		}
	}
	return ""
}

// A handoff note is a display hint only. It never grants review or promotion.
var timelineReady = regexp.MustCompile(`(^|\n)READY: [0-9a-f]{40}([0-9a-f]{24})? [0-9a-f]{32}$`)

// PrepareIssueAppend separates notes with a blank line and a bracketed
// author. A handoff can lead the latest note or finish the issue body.
// Searching every line would keep an old handoff after a rework request.
func timelineHandoff(body string) bool {
	body = strings.TrimSpace(body)
	if timelineReady.MatchString(body) {
		return true
	}
	var first string
	for part := range strings.SplitSeq(body, "\n\n") {
		if !strings.HasPrefix(part, "[") {
			continue
		}
		header, text, _ := strings.Cut(part, "\n")
		if strings.HasSuffix(header, "]") || strings.Contains(header, " verification ") {
			first, _, _ = strings.Cut(text, "\n")
		}
	}
	return timelineReady.MatchString(strings.TrimSpace(first))
}

func timelineState(v model.Issue, now time.Time) string {
	switch {
	case v.State == model.IssueClosed:
		return "closed"
	case v.Delivery == "released":
		return "released"
	case timelineHandoff(v.Body):
		return "ready"
	case v.WorkspaceView(now) == model.IssueViewInProgress:
		return "claimed"
	default:
		return "open"
	}
}
