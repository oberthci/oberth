package fake

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) HoldEndRecorded(ctx context.Context, q stateport.HoldEndQuery) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "HoldEndRecorded", false); err != nil {
		return false, err
	}
	if q.Generation < 0 {
		return false, nil
	}
	for _, row := range f.data.audits {
		a, ok := readReleaseAudit(row, q.RunID)
		if !ok || !matchesHoldEnd(a, q) {
			continue
		}
		switch a.Cycle.Operation {
		case "resume":
			if !q.ReleaseOnly {
				return true, nil
			}
		case "abandon", "abandon_ack":
			return true, nil
		}
	}
	return false, nil
}

func matchesHoldEnd(a stateport.HoldAudit, q stateport.HoldEndQuery) bool {
	return a.NodeID == q.NodeID && a.PodUID == q.PodUID && a.Cycle.NativeUID == q.NativeUID &&
		a.Cycle.RestartCount == q.RestartCount && a.Cycle.Generation > 0 && (q.Generation == 0 || a.Cycle.Generation == q.Generation)
}
