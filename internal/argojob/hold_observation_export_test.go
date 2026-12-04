package argojob

import (
	"context"

	"github.com/oberthci/oberth/internal/nativebinding"
)

// ObserveHoldsForTest runs one observer discovery without starting other workers.
func (e *Executor) ObserveHoldsForTest(ctx context.Context, b nativebinding.RunBinding) error {
	w, err := e.unpackedHold(ctx, b)
	if err != nil {
		return err
	}
	r, err := e.config.Runs.Run(ctx, b.RunID)
	if err != nil {
		return err
	}
	t := &tracking{binding: b, plan: r.Admission.Plan, holds: map[string]bool{}}
	_, err = e.reportHolds(ctx, t, w, e.config.Cache.Pods(w.Name))
	return err
}
