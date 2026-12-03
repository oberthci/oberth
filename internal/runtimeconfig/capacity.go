package runtimeconfig

import "errors"

// Capacity sizes source delivery and live agent connections independently of admission.
type Capacity struct {
	ConcurrentRuns int `json:"concurrent_runs"`
}

const (
	DefaultConcurrentRuns                  = 4
	ConnectionsPerIdentity                 = 64
	ConnectionFloorPerIdentity             = 4
	ObservationsPerIdentity                = 64
	DefaultRetainedObservationsPerIdentity = 1024
)

// ResolveObservationRetention bounds durable Tasks independently of source sizing.
func ResolveObservationRetention(input *int) (int, error) {
	if input == nil {
		return DefaultRetainedObservationsPerIdentity, nil
	}
	if *input < 1 || *input > 65536 {
		return 0, errors.New("retained observations per identity must be between 1 and 65536")
	}
	return *input, nil
}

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
