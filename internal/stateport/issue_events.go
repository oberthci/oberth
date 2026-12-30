package stateport

import (
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/model"
)

// ObserveIssueChange records only public issue facts in the existing transactional
// issue event. Full bodies, lock account metadata and private audit detail stay out.
func (a Action) ObserveIssueChange(before, after model.Issue) {
	a.ObserveIssue(after)
	for i := range a.Events {
		e := &a.Events[i].Event
		switch {
		case e.Kind == string(model.EventIssueUpdated):
			e.Data, _ = json.Marshal(a.issueChanges(before, after, *e))
		case leaseKind(e.Kind):
			// A lease event adds only a holder change; renewals record no history row.
			if rows := holderRows(a.issueChanges(before, after, *e)); len(rows) > 0 {
				e.Data, _ = json.Marshal(rows)
			}
		}
	}
}

// IssueAssignment routes assignment changes and notes using the owner at
// commit time. Only the issue ID and scope travel with the notification.
func (a Action) IssueAssignment(previous string, v model.Issue) []EventWrite {
	if v.Owner == "" {
		return nil
	}
	for _, w := range a.Events {
		e := w.Event
		if e.Kind != string(model.EventIssueUpdated) {
			continue
		}
		if v.Owner == previous && !slices.ContainsFunc(IssueEventActivity(e), func(row model.IssueActivity) bool { return row.Kind == "note" }) {
			return nil
		}
		notice := model.AgentEvent{Kind: string(model.EventIssueAssigned), Owner: v.Owner, At: e.At, IssueID: v.ID, Upstream: v.Upstream, Repo: v.Repo, Summary: "Assigned issue updated"}
		return []EventWrite{{Event: notice, Dedupe: w.Dedupe + ":assigned"}}
	}
	return nil
}

func leaseKind(kind string) bool {
	return kind == string(model.EventIssueLeased) || kind == string(model.EventIssueReleased)
}

func holderRows(rows []model.IssueActivity) []model.IssueActivity {
	return slices.DeleteFunc(rows, func(row model.IssueActivity) bool { return row.Kind != "holder" })
}

// IssueEventActivity reads the public payload, or the event's recorded summary
// when no detailed facts were recorded. Lease events contribute only holder
// changes. It never consults private audit payloads.
func IssueEventActivity(e model.AgentEvent) []model.IssueActivity {
	var rows []model.IssueActivity
	if len(e.Data) > 0 {
		_ = json.Unmarshal(e.Data, &rows)
	}
	if leaseKind(e.Kind) {
		return holderRows(rows)
	}
	if len(rows) == 0 {
		rows = []model.IssueActivity{{Time: e.At, Kind: "issue", Summary: e.Summary}}
	}
	return rows
}

func (a Action) issueChanges(before, after model.Issue, e model.AgentEvent) []model.IssueActivity {
	var rows []model.IssueActivity
	if len(e.Data) > 0 {
		_ = json.Unmarshal(e.Data, &rows)
	}
	add := func(kind, summary, status string) {
		rows = append(rows, model.IssueActivity{Time: e.At, Kind: kind, Summary: summary, Status: status, Actor: a.Actor})
	}
	if before.State != after.State {
		add("status", "Issue "+string(after.State), string(after.State))
	}
	holder := func(v model.Issue) string {
		if v.Lock != nil {
			return v.Lock.Owner
		}
		return "none"
	}
	if holder(before) != holder(after) {
		add("holder", "Holder: "+holder(after), "")
	}
	if after.Lock != nil && (before.Lock == nil || !before.Lock.ExpiresAt.Equal(after.Lock.ExpiresAt)) {
		summary := "Lock acquired"
		if before.Lock != nil {
			summary = "Lock renewed"
		}
		add("lock", summary, "")
	}
	if len(rows) == 0 {
		add("issue", e.Summary, "")
	}
	return rows
}
