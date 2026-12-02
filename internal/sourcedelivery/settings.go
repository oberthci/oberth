package sourcedelivery

import "github.com/oberthci/oberth/internal/runtimeconfig"

// ResolveSettings keeps builders below transfers, and reserves archives for
// every active load plus assist builders outside T. Auth covers active rechecks.
// The per-Workflow waiter ceiling stays fixed independently of fleet size.
// Linux cold-burst measurements support sixteen runs per builder; installation
// validates archive headroom against the data volume.
func ResolveSettings(input *runtimeconfig.Capacity) (Budgets, error) {
	c, err := runtimeconfig.ResolveCapacity(input)
	if err != nil {
		return Budgets{}, err
	}
	runs := c.ConcurrentRuns
	exports := (runs + 15) / 16
	transfers := 2 * exports
	return Budgets{Exports: exports, Archives: transfers + exports, Transfers: transfers,
		Auth: max(32, runs+transfers), WorkflowWaiters: 16}, nil
}
