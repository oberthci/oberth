package runlog

import (
	"context"
	"crypto/rand"
	"slices"
)

type pendingSource struct {
	Token string `json:"token"`
	InfrastructureReceipt
}

func (s *Store) sourceCapacity(id string, saved index, source *pendingSource) bool {
	if source == nil {
		return true
	}
	f := s.deliveries[id]
	return len(saved.PendingSources) < maxVolatileDeliveryReceipts && (f == nil || len(f.sources) < maxVolatileDeliveryReceipts)
}

func (s *Store) joinSource(id string, source *pendingSource) {
	if source == nil {
		return
	}
	f := s.deliveries[id]
	if f.sources == nil {
		f.sources = map[string]bool{}
	}
	f.sources[source.Token] = true
}

func validPendingSources(saved index) bool {
	if int64(len(saved.PendingSources)) > saved.PendingDeliveries || len(saved.PendingSources) > maxVolatileDeliveryReceipts {
		return false
	}
	seen := map[string]bool{}
	for _, p := range saved.PendingSources {
		if !validID(p.Token) || seen[p.Token] || !p.valid() || p.RunID != saved.RunID || p.Kind != "source" {
			return false
		}
		seen[p.Token] = true
	}
	return true
}

// BeginSourceDelivery binds callback uncertainty to the verified physical Pod.
// Only a fresh successful delivery can supersede its interrupted predecessor.
func (s *Store) BeginSourceDelivery(ctx context.Context, r InfrastructureReceipt) (InfrastructureReceipt, func(), error) {
	r.Kind = "source"
	if !r.valid() {
		return r, nil, checkID("")
	}
	r.sourceToken = ""
	pending := pendingSource{Token: rand.Text(), InfrastructureReceipt: r}
	done, err := s.beginDelivery(ctx, r.RunID, &pending)
	r.sourceToken = pending.Token
	return r, done, err
}

// Sources with synced receipts no longer need callback completion to survive a
// crash. Anonymous callbacks still require joining in their original process.
func pendingCallbacks(f *deliveryFlight, saved index) int64 {
	if f == nil {
		return 0
	}
	count := f.active + f.closed - int64(len(f.sources))
	for _, pending := range saved.PendingSources {
		if f.sources[pending.Token] {
			count++
		}
	}
	return count
}

// Receipt and reconciliation are one index write. Another live callback or a
// different physical identity cannot be discharged by this request's success.
func (s *Store) settleSource(saved *index, r InfrastructureReceipt, token string) bool {
	f := s.deliveries[r.RunID]
	if token == "" || !r.Delivered || r.Uncertain || f == nil || !f.sources[token] {
		return false
	}
	if !slices.ContainsFunc(saved.PendingSources, func(p pendingSource) bool { return p.Token == token && r.sameDelivery(p.InfrastructureReceipt) }) {
		return false
	}
	before := len(saved.PendingSources)
	saved.PendingSources = slices.DeleteFunc(saved.PendingSources, func(p pendingSource) bool {
		return r.sameDelivery(p.InfrastructureReceipt) && (p.Token == token || !f.sources[p.Token])
	})
	saved.PendingDeliveries -= int64(before - len(saved.PendingSources))
	return before != len(saved.PendingSources)
}
