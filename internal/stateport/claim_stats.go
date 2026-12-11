package stateport

import (
	"github.com/oberthci/oberth/internal/model"
	"time"
)

func NewClaimStats() model.ClaimStats {
	return model.ClaimStats{LiveBySource: map[string]int{"push": 0, "run": 0, "explicit": 0}}
}

// ObserveClaimStats consumes the same observed lock as issue list/get. Released
// claims and migrated history are excluded by callers before observation.
func ObserveClaimStats(out *model.ClaimStats, lock model.IssueLock, now time.Time) {
	if lock.Migrated {
		return
	}
	if lock.Live(now) {
		source := "explicit"
		if lock.RunLive {
			source = "run"
		}
		out.LiveBySource[source]++
		return
	}
	end := lock.ExpiresAt
	if lock.EndedAt != nil {
		end = *lock.EndedAt
	}
	if !end.Before(now.Add(-24*time.Hour)) && end.Before(now) {
		out.EndedUnrenewed24h++
	}
}
