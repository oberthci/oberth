package installer

import (
	"fmt"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

const maintenanceNotice = "Server away: about a minute; running and queued work continues. The workflow controller may restart.\nNew pushes, log follow and commands may wait or fail during that time."
const maintenanceHoldLimit = 5

// UpgradeHoldClockNotice describes the Pod clock without promising an outage duration.
const UpgradeHoldClockNotice = "Hold clocks continue during server downtime; deadlines are not extended."

type maintenanceActivity struct {
	runs  int
	holds HoldSummary
}

// HoldSummary counts every armed hold while retaining bounded refusal detail.
// This is an installer review value, not a persisted or public API payload.
type HoldSummary struct {
	Count   int
	Holds   []model.LiveHold
	Profile string
}

// Add includes unreadable armed holds; an unarmed row cannot block maintenance.
func (s *HoldSummary) Add(hold model.LiveHold) {
	if hold.PodUID == "" {
		return
	}
	s.Count++
	if len(s.Holds) < maintenanceHoldLimit {
		s.Holds = append(s.Holds, hold)
	}
}

func (s HoldSummary) refusal() error {
	lines := []string{fmt.Sprintf("%d holds are live; release or wait for holds to expire.", s.Count)}
	shown := len(s.Holds)
	for _, hold := range s.Holds {
		short := hold.RunID[:min(8, len(hold.RunID))]
		step := hold.Step
		if step == "" {
			step = hold.NodeID
		}
		lines = append(lines, fmt.Sprintf("Run %s; step %s; time left %s.", short, step, maintenanceHoldRemaining(hold)), publicerr.HoldReleaseCommand(hold.RunID, hold.Step, s.Profile))
	}
	if s.Count > shown {
		lines = append(lines, fmt.Sprintf("and %d more", s.Count-shown))
	}
	return described("holds-live", nil, strings.Join(lines, "\n"))
}

func maintenanceHoldRemaining(hold model.LiveHold) string {
	if hold.AvailabilityUnknown {
		return "unknown"
	}
	remaining := (time.Duration(max(0, hold.RemainingSeconds)) * time.Second).String()
	if hold.TTLPaused {
		return remaining + " (paused)"
	}
	return remaining
}
