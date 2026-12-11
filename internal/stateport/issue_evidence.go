package stateport

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"time"
)

// IssueBranch selects existing evidence in one authorized repository.
type IssueBranch struct {
	Repo, Ref string
	// IssueID fences delivery to this issue's current failure/work episode.
	IssueID int64
}

// IssueActivityQuery selects a branch window, or scoped recorded issue history.
// Both reads return at most 50 rows; branch windows are at most 24 hours.
type IssueActivityQuery struct {
	All   bool
	Scope IssueScope
	IssueBranch
	Since, Until time.Time
}

func (q IssueActivityQuery) Valid() bool {
	return !q.Until.Before(q.Since) && q.Until.Sub(q.Since) <= 24*time.Hour
}

func IssueLeaseRunState(status stepmodel.RunStatus, steps []stepmodel.RunStep, reason string) string {
	if status != stepmodel.RunQueued && status != stepmodel.RunRunning {
		return string(status)
	}
	for _, s := range steps {
		if s.Status == stepmodel.StepHeld {
			return "held"
		}
	}
	if reason == "waiting for a lock" {
		return "lock_wait"
	}
	for _, s := range steps {
		if s.DisplayReason == "waiting for a lock" {
			return "lock_wait"
		}
	}
	return string(status)
}

// IssueLeaseRunActivity selects a current held/running/waiting step in plan order.
func IssueLeaseRunActivity(steps []stepmodel.RunStep, created time.Time) (string, time.Time) {
	name := ""
	held := false
	for _, step := range steps {
		for _, at := range []*time.Time{step.StartedAt, step.FinishedAt} {
			if at != nil && at.After(created) {
				created = *at
			}
		}
		if step.Status == stepmodel.StepHeld && !held {
			name = step.Name
			held = true
		}
		if name == "" && (step.Status == stepmodel.StepRunning || step.DisplayReason == "waiting for a lock") {
			name = step.Name
		}
	}
	return name, created
}
