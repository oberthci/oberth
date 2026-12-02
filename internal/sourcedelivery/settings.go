package sourcedelivery

import "errors"

// Settings sizes source delivery only; native run admission is independent.
type Settings struct {
	ConcurrentRuns int `json:"concurrent_runs"`
}

const DefaultConcurrentRuns = 4

// ResolveSettings keeps builders below transfers, and reserves an archive for
// every active load. Auth covers an initial burst plus all active rechecks.
// The per-Workflow waiter ceiling stays fixed independently of fleet size.
// The conservative sizing rule retains the four-run allocation by default;
// larger profiles require Linux burst and scratch-headroom qualification.
func ResolveSettings(input *Settings) (Budgets, error) {
	runs := DefaultConcurrentRuns
	if input != nil {
		runs = input.ConcurrentRuns
	}
	if runs < 1 || runs > 100 {
		return Budgets{}, errors.New("source runs must be between 1 and 100")
	}
	exports := (runs + 15) / 16
	transfers := 2 * exports
	return Budgets{Exports: exports, Archives: transfers, Transfers: transfers,
		Auth: max(32, runs+transfers), WorkflowWaiters: 16}, nil
}
