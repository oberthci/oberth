package stateport

import (
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func NewClaimStats() model.ClaimStats {
	return model.ClaimStats{LiveBySource: map[string]int{"push": 0, "run": 0, "explicit": 0}}
}

func claimSource(lock model.IssueLock) string {
	switch {
	case lock.RunLive:
		return "run"
	case lock.FromPush:
		return "push"
	default:
		return "explicit"
	}
}

// ObserveClaimStats consumes the same observed lock as issue list/get. Released
// claims are excluded by callers before observation. Merged work needs no renewal.
func ObserveClaimStats(out *model.ClaimStats, lock model.IssueLock, now time.Time, runEnd *time.Time) bool {
	if lock.Migrated || lock.Merged {
		return true
	}
	if lock.Live(now) {
		out.LiveBySource[claimSource(lock)]++
		return true
	}
	end := lock.ExpiresAt
	if runEnd != nil && lock.EndedAt == nil {
		if runEnd.IsZero() {
			return false
		}
		if runEnd.After(end) {
			end = *runEnd
		}
	}
	if lock.EndedAt != nil {
		end = *lock.EndedAt
	}
	if !end.Before(now.Add(-24*time.Hour)) && end.Before(now) {
		out.EndedUnrenewed24h++
	}
	return true
}

// ClaimRunEnd returns a claim's latest covering-run end: nil without one, zero
// when that end is unknown.
func ClaimRunEnd(ends map[int64]time.Time, id int64) *time.Time {
	if at, ok := ends[id]; ok {
		return &at
	}
	return nil
}

// ObserveClaimRunEnd reuses the lease's actor, branch, repository and acquisition
// matching with a completed run's former live state; a run ends only the claims
// it covered. Zero means matching completion evidence exists but its end is unknown.
func ObserveClaimRunEnd(ends map[int64]time.Time, members []model.Issue, run model.IssueLeaseRun, end *time.Time) {
	run.State = "running"
	for _, member := range members {
		if !run.Keeps(member) {
			continue
		}
		key := member.ID
		previous, seen := ends[key]
		if seen && previous.IsZero() {
			continue
		}
		if end == nil {
			ends[key] = time.Time{}
		} else if !seen || end.After(previous) {
			ends[key] = *end
		}
	}
}
