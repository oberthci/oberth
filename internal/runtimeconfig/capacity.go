package runtimeconfig

import "errors"

// Capacity sizes source delivery and agent observation, independently of admission.
// The existing source_delivery.concurrent_runs setting is the only sizing input.
type Capacity struct {
	ConcurrentRuns int `json:"concurrent_runs"`
}

const (
	DefaultConcurrentRuns           = 4
	ConnectionsPerIdentity          = 64
	ConnectionFloorPerIdentity      = 4
	ObservationsPerIdentity         = 64
	RetainedObservationsPerIdentity = 1024
)

func ResolveCapacity(input *Capacity) (Capacity, error) {
	c := Capacity{ConcurrentRuns: DefaultConcurrentRuns}
	if input != nil {
		c = *input
	}
	if c.ConcurrentRuns < 1 || c.ConcurrentRuns > 100 {
		return Capacity{}, errors.New("source runs must be between 1 and 100")
	}
	return c, nil
}

// GlobalConnections is the shared pool, beyond each enrolled identity's floor.
// Preserve the existing 256 native streams even at the default sizing.
func (c Capacity) GlobalConnections() int {
	return max(256, ConnectionsPerIdentity+c.ConcurrentRuns)
}
