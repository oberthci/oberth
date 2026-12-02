package api

import (
	"sync"

	"github.com/oberthci/oberth/internal/runtimeconfig"
)

// Each identity's first four connections are outside the shared pool.
func (s *Server) reserveStream(kind, identity string) (func(), error) {
	r := &s.reservations
	r.mu.Lock()
	defer r.mu.Unlock()
	key := kind + ":" + identity
	if r.counts[key] >= runtimeconfig.ConnectionsPerIdentity {
		return nil, refusal(kind + "Identity")
	}
	if r.counts[key] >= runtimeconfig.ConnectionFloorPerIdentity {
		if r.counts[kind] >= s.config.Capacity.GlobalConnections() {
			return nil, refusal(kind + "Installation")
		}
		r.counts[kind]++
	}
	r.counts[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			// Releasing any connection promotes a shared connection into the floor.
			if r.counts[key] > runtimeconfig.ConnectionFloorPerIdentity {
				r.counts[kind]--
				if r.counts[kind] == 0 {
					delete(r.counts, kind)
				}
			}
			r.counts[key]--
			if r.counts[key] == 0 {
				delete(r.counts, key)
			}
		})
	}, nil
}
