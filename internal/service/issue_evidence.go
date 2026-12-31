package service

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) issueAgentFilter(ctx context.Context, q *apicontract.AgentRosterQuery, f *model.IssueFilter) error {
	roster := apicontract.ReadAgentRoster(ctx)
	if f.Agent == "" || roster == nil {
		return nil
	}
	q.Now = s.c.Now()
	q.Filter = &apicontract.IssueBookingSnapshot{Rows: map[int64]map[string]model.OnlineAgent{}}
	_, err := roster(ctx, *q)
	if err != nil {
		return err
	}
	f.LiveAgents = make(map[int64][]string, len(q.Filter.Rows))
	for id, rows := range q.Filter.Rows {
		for _, row := range rows {
			f.LiveAgents[id] = append(f.LiveAgents[id], row.WorkerLabel())
		}
	}
	return nil
}

func observeIssueListAgents(ctx context.Context, q apicontract.AgentRosterQuery, c apicontract.Caller, page stateport.IssuePage) (model.AgentsOnline, map[int64]map[string]model.OnlineAgent, error) {
	workspace := page.Workspace != nil
	if roster := apicontract.ReadAgentRoster(ctx); roster != nil {
		var bookings map[int64]map[string]model.OnlineAgent
		includeRows := workspace && c.HTTPRead
		if q.Filter != nil && q.Filter.WithClaims != nil {
			if includeRows {
				bookings = q.Filter.Rows
			}
			return model.OnlineAgents(q.Filter.WithClaims(q.Claims), includeRows), bookings, nil
		}
		if includeRows {
			bookings = make(map[int64]map[string]model.OnlineAgent, len(page.Issues))
			for _, v := range page.Issues {
				bookings[v.ID] = nil
			}
		}
		q.IssueBookings = bookings
		agents, err := roster(ctx, q)
		return model.OnlineAgents(agents, includeRows), bookings, err
	}
	includeRows := workspace && c.PassiveRead
	if presence := apicontract.Presence(ctx); presence != nil && includeRows {
		presence.ObserveAgents(c.Actor, q.Now, page.LeaseAgents)
	}
	return model.OnlineAgents(page.LeaseAgents, includeRows), nil, nil
}

func (s *Service) issueDetailResult(ctx context.Context, c apicontract.Caller, v model.Issue, now time.Time) (model.Issue, error) {
	if v.Repo != "" && c.Actor.CanTouchRepository(v.Repo) {
		var err error
		v.ReviewPage, err = s.c.Runs.Reviews(ctx, v.Repo, "", v.ID)
		if err != nil {
			return v, err
		}
	}
	var bookings []model.OnlineAgent
	if roster := apicontract.ReadAgentRoster(ctx); roster != nil {
		q := apicontract.AgentRosterQuery{Scope: issueReadScope(c.Actor), Issue: v.ID, Now: now}
		if v.Lock != nil {
			q.Claims = []stateport.AgentClaim{{Issue: v.ID, Upstream: v.Upstream, Repo: v.Repo, Lock: *v.Lock}}
		}
		rows, err := roster(ctx, q)
		if err != nil {
			return v, err
		}
		online := model.OnlineAgents(rows, c.HTTPRead)
		// The claim already names its agent; rows add the connected ones.
		bookings = slices.DeleteFunc(online.Rows, func(row model.OnlineAgent) bool { return row.State != "connected" })
		online.Rows = nil
		v.Agents = &online
	}
	raw, err := json.Marshal(v)
	if err == nil && len(raw) > issueReadBytes {
		return model.Issue{}, refuse(issueTooLarge)
	}
	if v.Agents != nil {
		// The booking store caps the roster and HTTP applies its own output limit.
		v.Agents.Rows = bookings
	}
	return v, s.checkIssueDelivery(ctx, c.Actor, v.ID, err)
}

func (s *Service) issueActivity(ctx context.Context, a actor.Actor, v *model.Issue, q stateport.IssueActivityQuery) error {
	now, since, all := q.Until, q.Since, q.All
	b := stateport.IssueBranch{Repo: v.Repo, Ref: v.Branch, IssueID: v.ID}
	q.IssueBranch, q.Scope = b, issueReadScope(a)
	if all || b.Ref != "" && a.CanTouchRepository(b.Repo) {
		rows, err := s.c.People.Issues.IssueActivity(ctx, q)
		if err != nil {
			return err
		}
		v.Activity = repositoryIssueActivity(a, b.Repo, rows)
	}
	if all {
		for _, entry := range v.History {
			v.Activity = append(v.Activity, model.IssueActivity{Time: entry.At, Kind: entry.Kind, Summary: model.IssueActivityText(entry.Text), Status: string(entry.State), Actor: entry.Author})
		}
	}
	if presence := apicontract.Presence(ctx); presence != nil && v.Lock != nil {
		if row := presence.LastCall(a, v.Lock.Owner, v.Repo, now); row != nil && !row.Time.Before(since) && !row.Time.After(now) {
			v.Activity = append(v.Activity, *row)
		}
	}
	s.mentionRunActivity(ctx, a, v, q)
	slices.SortStableFunc(v.Activity, func(a, b model.IssueActivity) int { return b.Time.Compare(a.Time) })
	v.Activity = v.Activity[:min(model.IssueActivityLimit, len(v.Activity))]
	return nil
}

func (s *Service) mentionRunActivity(ctx context.Context, a actor.Actor, v *model.Issue, q stateport.IssueActivityQuery) {
	if v.RunID == "" || !a.CanTouchRepository(v.Repo) || slices.ContainsFunc(v.Activity, func(row model.IssueActivity) bool {
		return row.Kind == "run" && row.RunID == v.RunID
	}) {
		return
	}
	run, err := s.c.Runs.LookupRun(ctx, []string{v.Repo}, v.RunID)
	if err != nil || run.ID != v.RunID || run.Repo != v.Repo || terminal(run.Status) {
		return
	}
	if run.CreatedAt.After(q.Until) || !q.All && run.CreatedAt.Before(q.Since) {
		return
	}
	v.Activity = append(v.Activity, model.IssueActivity{Time: run.CreatedAt, Kind: "run", Summary: model.IssueActivityText(run.Ref),
		Status: string(run.Status), Actor: run.Origin.Actor, RunID: run.ID})
}

func repositoryIssueActivity(a actor.Actor, repo string, rows []model.IssueActivity) []model.IssueActivity {
	if !a.CanTouchRepository(repo) {
		return slices.DeleteFunc(rows, func(row model.IssueActivity) bool { return row.Kind == "delivery" })
	}
	return rows
}

// observeDelivery reads the delivery of rows in one evidence snapshot, for
// the replies that carry it.
func (s *Service) observeDelivery(ctx context.Context, a actor.Actor, rows []model.Issue) {
	ids := []int64{}
	for _, v := range rows {
		if v.Kind == model.IssueManual && v.Repo != "" && a.CanTouchRepository(v.Repo) {
			ids = append(ids, v.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	delivery, err := s.c.People.Issues.IssueDelivery(ctx, issueReadScope(a), ids)
	for i, v := range rows {
		rows[i].Delivery = delivery[v.ID]
		if err != nil && slices.Contains(ids, v.ID) {
			rows[i].Delivery = "unknown"
		}
	}
}

func (s *Service) checkIssueDelivery(ctx context.Context, a actor.Actor, id int64, err error) error {
	if err != nil || !a.PushOnly() {
		return err
	}
	_, err = s.issue(ctx, a, id)
	return err
}
