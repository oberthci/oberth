package argojob

import "context"

// Shutdown seals the last committed prefix without changing execution evidence.
// The existing observation budget bounds this final database-only fence.
func (e *Executor) shutdownTiming(parent context.Context) {
	if e.config.Timing == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), e.config.ObservationTimeout)
	defer cancel()
	e.timings.mu.Lock()
	owners := make([]*timingOwner, 0, len(e.timings.owners))
	for _, owner := range e.timings.owners {
		owner.closeTiming(e.config.Now())
		owners = append(owners, owner)
	}
	e.timings.mu.Unlock()
	for _, owner := range owners {
		if err := owner.owner.sealTiming(ctx, &tracking{binding: owner.binding}); err != nil {
			e.logError(ctx, owner.binding.RunID, err)
		}
	}
}
