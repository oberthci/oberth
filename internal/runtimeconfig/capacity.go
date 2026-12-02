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

// GlobalConnections preserves one identity's existing allowance and leaves
// one connection per expected agent available to other identities.
func (c Capacity) GlobalConnections() int {
	return ConnectionsPerIdentity + c.ConcurrentRuns
}

// GlobalObservations leaves four Tasks per expected agent beyond the existing
// single-identity allowance, for independent run, hold, event and promotion waits.
func (c Capacity) GlobalObservations() int {
	return ObservationsPerIdentity + 4*c.ConcurrentRuns
}
