package fake

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) HoldResumed(ctx context.Context, q stateport.HoldAction) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "HoldResumed", false); err != nil {
		return false, err
	}
	for _, row := range f.data.audits {
		if a, ok := bannerAudit(row, q); ok && a.Cycle.Operation == "resume" {
			return true, nil
		}
	}
	return false, nil
}
