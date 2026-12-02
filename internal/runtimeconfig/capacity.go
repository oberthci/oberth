package runtimeconfig

import "errors"

// Capacity sizes source delivery and agent observation, independently of admission.
// The existing source_delivery.concurrent_runs setting is the only sizing input.
type Capacity struct {
	ConcurrentRuns int `json:"concurrent_runs"`
}

const (
	DefaultConcurrentRuns           = 4
	ObservationsPerIdentity         = 4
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
