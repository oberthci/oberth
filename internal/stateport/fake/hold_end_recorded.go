package fake

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) HoldEndRecorded(ctx context.Context, q stateport.HoldAction) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "HoldEndRecorded", false); err != nil {
		return false, err
	}
	if q.Cycle == nil || q.Cycle.Generation < 1 {
		return false, nil
	}
	for _, row := range f.data.audits {
		if a, ok := bannerAudit(row, q); ok && a.Cycle.RestartCount == q.Cycle.RestartCount {
			switch a.Cycle.Operation {
			case "resume", "abandon", "abandon_ack":
				return true, nil
			}
		}
	}
	return false, nil
}
