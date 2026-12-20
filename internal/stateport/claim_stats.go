package stateport

import (
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func NewClaimStats() model.ClaimStats {
	return model.ClaimStats{LiveBySource: map[string]int{"push": 0, "run": 0, "explicit": 0}}
}

// ObserveClaimStats consumes the same observed lock as issue list/get. Released
// claims are excluded by callers before observation. Merged work needs no renewal.
func ObserveClaimStats(out *model.ClaimStats, lock model.IssueLock, now time.Time, runEnds map[model.IssueSession]time.Time) bool {
	if lock.Migrated || lock.Merged {
		return true
	}
	if lock.Live(now) {
		source := "explicit"
		if lock.RunLive {
			source = "run"
		}
		out.LiveBySource[source]++
		return true
	}
	end := lock.ExpiresAt
	if runEnd, ok := runEnds[lock.Session()]; ok && lock.EndedAt == nil {
		if runEnd.IsZero() {
			return false
		}
		if runEnd.After(end) {
			end = runEnd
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

// ObserveClaimRunEnd reuses the lease's actor, branch, repository, acquisition
// and session matching with a completed run's former live state. Zero means
// matching completion evidence exists but its end is unknown.
func ObserveClaimRunEnd(ends map[model.IssueSession]time.Time, members []model.Issue, run model.IssueLeaseRun, end *time.Time) {
	run.State = "running"
	for _, member := range members {
		if !run.Keeps(member) {
			continue
		}
		key := member.Lock.Session()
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
