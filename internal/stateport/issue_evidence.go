package stateport

import "time"

// IssueBranch selects existing evidence in one authorized repository.
type IssueBranch struct{ Repo, Ref string }

// IssueActivityQuery is bounded by the service to at most 24 hours and 50 rows.
type IssueActivityQuery struct {
	IssueBranch
	Since, Until time.Time
}

func (q IssueActivityQuery) Valid() bool {
	return !q.Until.Before(q.Since) && q.Until.Sub(q.Since) <= 24*time.Hour
}
